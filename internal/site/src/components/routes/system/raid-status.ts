import type { SmartAttribute } from "@/types"

export type RaidLabel = "ok" | "rebuilding" | "degraded" | "failed"

export type RaidStatus = {
	label: RaidLabel
	variant: "success" | "warning" | "danger"
	progress?: number
}

export type RaidDevice = {
	id: string
	system: string
	name: string
	state: string
	type: string
	attributes?: SmartAttribute[]
}

const rebuildActions = new Set(["resync", "recover", "reshape"])
const fractionPattern = /^(\d+)\s*\/\s*(\d+)$/
const percentPattern = /^(\d+(?:\.\d+)?)%$/

function attribute(device: Pick<RaidDevice, "attributes">, name: string) {
	return device.attributes?.find((item) => item.n === name)?.rs?.trim()
}

function parseProgress(raw: string | undefined): number | undefined {
	if (raw == null) return undefined
	const text = raw.trim()
	if (text === "" || text.toLowerCase() === "none") return undefined

	const fraction = fractionPattern.exec(text)
	if (fraction) {
		const completed = Number(fraction[1])
		const total = Number(fraction[2])
		if (!Number.isSafeInteger(completed) || !Number.isSafeInteger(total) || completed < 0 || total <= 0) {
			return undefined
		}
		return Math.min(100, Math.round((completed / total) * 100))
	}

	const percent = percentPattern.exec(text)
	if (!percent) return undefined
	const value = Number(percent[1])
	if (!Number.isFinite(value) || value < 0) return undefined
	return Math.min(100, Math.round(value))
}

/** Maps a stored mdraid device to the overview status. FAILED wins over any sync action. */
export function getRaidStatus(device: Pick<RaidDevice, "state" | "attributes">): RaidStatus {
	const state = device.state.trim().toUpperCase()
	if (state === "FAILED") return { label: "failed", variant: "danger" }

	const action = (attribute(device, "SyncAction") ?? "").toLowerCase()
	if (state === "WARNING" && rebuildActions.has(action)) {
		const progress = parseProgress(attribute(device, "SyncCompleted"))
		return progress === undefined
			? { label: "rebuilding", variant: "warning" }
			: { label: "rebuilding", variant: "warning", progress }
	}
	if (state === "WARNING") return { label: "degraded", variant: "warning" }
	return { label: "ok", variant: "success" }
}

/** Applies one realtime event. A record that leaves this system or mdraid is removed. */
export function applyRaidDevices(devices: RaidDevice[], action: string, record: RaidDevice, systemId: string) {
	if (action === "delete" || record.system !== systemId || record.type !== "mdraid") {
		return devices.filter((device) => device.id !== record.id)
	}
	const index = devices.findIndex((device) => device.id === record.id)
	if (index === -1) return [record, ...devices]
	const next = devices.slice()
	next[index] = record
	return next
}
