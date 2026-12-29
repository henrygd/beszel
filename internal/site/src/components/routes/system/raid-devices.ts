import type PocketBase from "pocketbase"
import type { RecordSubscription, UnsubscribeFunc } from "pocketbase"
import { applyRaidDevices, type RaidDevice } from "./raid-status"

const fields = "id,system,name,state,type,attributes,capacity,updated"

export function watchRaidDevices(pb: PocketBase, systemId: string | undefined, publish: (rows: RaidDevice[]) => void) {
	const devices = pb.collection<RaidDevice>("smart_devices")
	const controller = new AbortController()
	const { signal } = controller
	let unsubscribe: UnsubscribeFunc | undefined
	let rows: RaidDevice[] | undefined
	// PocketBase sends full records, so only the last event per device is needed during loading.
	const pending = new Map<string, RecordSubscription<RaidDevice>>()

	function apply(current: RaidDevice[], { action, record }: RecordSubscription<RaidDevice>) {
		return applyRaidDevices(current, action, record, systemId ?? record.system)
	}

	function onChange(event: RecordSubscription<RaidDevice>) {
		if (signal.aborted) return
		if (!rows) {
			pending.set(event.record.id, event)
			return
		}
		const next = apply(rows, event)
		if (next !== rows) publish(next)
		rows = next
	}

	async function load() {
		try {
			// Filtering the subscription would hide updates that move a device out of scope.
			unsubscribe = await devices.subscribe("*", onChange, { fields })
		} catch (error) {
			if (!signal.aborted) console.error("Failed to subscribe to RAID updates:", error)
		}
		if (signal.aborted) {
			await unsubscribe?.()
			return
		}

		let snapshot: RaidDevice[]
		try {
			snapshot = await devices.getFullList({
				filter: systemId
					? pb.filter("system = {:system} && type = {:type}", { system: systemId, type: "mdraid" })
					: pb.filter("type = {:type}", { type: "mdraid" }),
				fields,
				sort: "name",
				signal,
				// The SMART table can fetch the same collection concurrently.
				requestKey: null,
			})
		} catch (error) {
			if (signal.aborted) return
			console.error("Failed to fetch RAID devices:", error)
			snapshot = []
		}
		if (signal.aborted) return
		rows = snapshot
		for (const event of pending.values()) rows = apply(rows, event)
		pending.clear()
		publish(rows)
	}

	load()
	return () => {
		controller.abort()
		unsubscribe?.()
	}
}
