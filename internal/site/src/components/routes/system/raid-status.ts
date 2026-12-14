import type { SmartAttribute } from "@/types"

export type RaidHealth = "ok" | "warning" | "failed" | "unknown"
export type RaidSync = "rebuilding" | "checking" | "repairing"

export type RaidStatus = {
	health: RaidHealth
	variant: "success" | "warning" | "danger" | "outline"
	sync?: RaidSync
	progress?: number
	level?: string
	members?: number
}

export type RaidDevice = {
	id: string
	system: string
	name: string
	state: string
	type: string
	capacity?: number
	updated?: string
	attributes?: SmartAttribute[]
}

const rebuildActions = new Set(["resync", "recover", "reshape"])
const fractionPattern = /^(\d+)\s*\/\s*(\d+)$/

function attribute(device: Pick<RaidDevice, "attributes">, name: string) {
	return device.attributes?.find((item) => item.n === name)
}

function attributeText(device: Pick<RaidDevice, "attributes">, name: string) {
	return attribute(device, name)?.rs?.trim()
}

function attributeCount(device: Pick<RaidDevice, "attributes">, name: string) {
	const value = attribute(device, name)?.rv
	if (value == null || !Number.isSafeInteger(value) || value <= 0) return undefined
	return value
}

/** Parses sysfs sync_completed, which is "done / total" in sectors, or "none" / "delayed". */
function parseProgress(raw: string | undefined): number | undefined {
	const fraction = fractionPattern.exec(raw?.trim() ?? "")
	if (!fraction) return undefined
	const completed = Number(fraction[1])
	const total = Number(fraction[2])
	if (!Number.isSafeInteger(completed) || !Number.isSafeInteger(total) || total <= 0) return undefined
	return Math.min(100, Math.round((completed / total) * 100))
}

function healthOf(state: string): Pick<RaidStatus, "health" | "variant"> {
	if (state === "FAILED") return { health: "failed", variant: "danger" }
	// WARNING covers more than a degraded array: the agent also reports it for a
	// resync of a clean array, a nonzero mismatch count, and arrays that may still
	// be redundant (sparse QNAP slots, mirrors with two or more active members).
	if (state === "WARNING") return { health: "warning", variant: "warning" }
	if (state === "PASSED") return { health: "ok", variant: "success" }
	return { health: "unknown", variant: "outline" }
}

function syncOf(action: string): RaidSync | undefined {
	if (rebuildActions.has(action)) return "rebuilding"
	if (action === "check") return "checking"
	if (action === "repair") return "repairing"
	return undefined
}

/** Maps a stored mdraid device to health and, separately, any sync activity. */
export function getRaidStatus(device: Pick<RaidDevice, "state" | "attributes">): RaidStatus {
	const state = device.state.trim().toUpperCase()
	const status: RaidStatus = { ...healthOf(state) }

	const level = attributeText(device, "RaidLevel")
	if (level) status.level = level
	// raid_disks counts slots, not disks: QNAP reserves 32 and populates a few.
	// md reports degraded as raid_disks minus active disks, so subtract it.
	const slots = attributeCount(device, "RaidDisks")
	const members = slots === undefined ? undefined : slots - (attributeCount(device, "Degraded") ?? 0)
	if (members !== undefined && members > 0) status.members = members

	const sync = syncOf((attributeText(device, "SyncAction") ?? "").toLowerCase())
	if (!sync) return status

	status.sync = sync
	const progress = parseProgress(attributeText(device, "SyncCompleted"))
	if (progress !== undefined) status.progress = progress
	return status
}

/**
 * Applies one realtime event. A record that leaves this system or mdraid is removed.
 * Returns the same array when nothing changes, so React can skip the re-render.
 */
export function applyRaidDevices(devices: RaidDevice[], action: string, record: RaidDevice, systemId: string) {
	const index = devices.findIndex((device) => device.id === record.id)
	if (action === "delete" || record.system !== systemId || record.type !== "mdraid") {
		return index === -1 ? devices : devices.filter((device) => device.id !== record.id)
	}
	if (index === -1) return [record, ...devices]
	const next = devices.slice()
	next[index] = record
	return next
}
