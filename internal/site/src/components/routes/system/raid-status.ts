import type { SmartAttribute } from "@/types"

export type RaidHealth = "ok" | "degraded" | "failed" | "unknown"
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
const percentPattern = /^(\d+(?:\.\d+)?)%$/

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

function healthOf(state: string): Pick<RaidStatus, "health" | "variant"> {
	if (state === "FAILED") return { health: "failed", variant: "danger" }
	if (state === "WARNING") return { health: "degraded", variant: "warning" }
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
	const members = attributeCount(device, "RaidDisks")
	if (members !== undefined) status.members = members

	const sync = syncOf((attributeText(device, "SyncAction") ?? "").toLowerCase())
	if (!sync) return status

	status.sync = sync
	const progress = parseProgress(attributeText(device, "SyncCompleted"))
	if (progress !== undefined) status.progress = progress
	return status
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
