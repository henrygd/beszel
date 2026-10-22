import { atom, computed, map, type ReadableAtom } from "nanostores"
import type { AlertMap, ChartSync, ChartTimes, SystemRecord, TagRecord, UpdateInfo, UserSettings } from "@/types"
import { pb } from "./api"
import { Unit } from "./enums"

/** Default layout width. Used as fallback when user setting is unset. */
export const defaultLayoutWidth = 1600

/** Store if user is authenticated */
export const $authenticated = atom(pb.authStore.isValid)

/** Map of system records by name */
export const $allSystemsByName = map<Record<string, SystemRecord>>({})
/** Map of system records by id */
export const $allSystemsById = map<Record<string, SystemRecord>>({})
/** Map of up systems by id */
export const $upSystems = map<Record<string, SystemRecord>>({})
/** Map of down systems by id */
export const $downSystems = map<Record<string, SystemRecord>>({})
/** Map of paused systems by id */
export const $pausedSystems = map<Record<string, SystemRecord>>({})
/** List of all system records */
export const $systems: ReadableAtom<SystemRecord[]> = computed($allSystemsById, Object.values)
/** Whether any system has Proxmox VE monitoring configured (shows the Proxmox page link) */
export const $hasProxmox: ReadableAtom<boolean> = computed($systems, (systems) =>
	systems.some((system) => !!system.info?.pvc)
)
/** Whether the initial systems list has been fetched */
export const $systemsLoaded = atom(false)

/** Map of tag records by id */
export const $tagsById = map<Record<string, TagRecord>>({})
/** List of all tag records, sorted by name */
export const $tags: ReadableAtom<TagRecord[]> = computed($tagsById, (tagsById) =>
	Object.values(tagsById).sort((a, b) => a.name.localeCompare(b.name))
)

/** Map of alert records by system id and alert name */
export const $alerts = map<AlertMap>({})

/** SSH public key */
export const $publicKey = atom("")

/** New version info if an update is available, otherwise undefined */
export const $newVersion = atom<UpdateInfo | undefined>()

/** Chart time period used when user settings don't provide one */
export const defaultChartTime: ChartTimes = "1h"

/** Chart time period */
export const $chartTime = atom<ChartTimes>(defaultChartTime)

/** Whether to display average or max chart values */
export const $maxValues = atom(false)

const logTimestampsKey = "besz-log-ts"

/** Whether to show timestamps in Docker and systemd logs */
export const $showLogTimestamps = atom<boolean>(JSON.parse(globalThis.localStorage?.getItem(logTimestampsKey) ?? "true"))

export function toggleLogTimestamps() {
	const next = !$showLogTimestamps.get()
	$showLogTimestamps.set(next)
	globalThis.localStorage?.setItem(logTimestampsKey, JSON.stringify(next))
}

// export const UserSettingsSchema = v.object({
// 	chartTime: v.picklist(["1h", "12h", "24h", "1w", "30d"]),
// 	emails: v.optional(v.array(v.pipe(v.string(), v.email())), [pb?.authStore?.record?.email ?? ""]),
// 	webhooks: v.optional(v.array(v.string())),
// 	colorWarn: v.optional(v.pipe(v.number(), v.minValue(1), v.maxValue(100))),
// 	colorDanger: v.optional(v.pipe(v.number(), v.minValue(1), v.maxValue(100))),
// 	unitTemp: v.optional(v.enum(Unit)),
// 	unitNet: v.optional(v.enum(Unit)),
// 	unitDisk: v.optional(v.enum(Unit)),
// })

/** User settings */
export const $userSettings = map<UserSettings>({
	chartTime: defaultChartTime,
	emails: [pb.authStore.record?.email || ""],
	unitNet: Unit.Bytes,
	unitTemp: Unit.Celsius,
})

/** Chart time period stored in user settings, or the default if it's missing */
export function getUserChartTime(settings: UserSettings = $userSettings.get()): ChartTimes {
	return settings.chartTime || defaultChartTime
}

/**
 * Apply settings loaded from the database, including the default chart time.
 * Other settings writes don't touch $chartTime so they can't reset the active chart range.
 */
export function hydrateUserSettings(settings: UserSettings) {
	$userSettings.set(settings)
	$chartTime.set(getUserChartTime(settings))
}

/** Whether hovering one chart shows the same point in time on all other charts */
const chartSyncModes: ReadonlySet<ChartSync> = new Set(["off", "crosshair", "tooltip"])

// unknown or stale saved values fall back to "off" so sync state always matches a radio option
export const $chartSync: ReadableAtom<ChartSync> = computed($userSettings, (settings) =>
	settings.chartSync && chartSyncModes.has(settings.chartSync) ? settings.chartSync : "off"
)

/** Container chart filter */
export const $containerFilter = atom("")

/** Proxmox guest chart filter */
export const $proxmoxFilter = atom("")

/** Container chart stack filter; empty means all stacks */
export const $containerStackFilter = atom<Set<string>>(new Set())

/** Stack of each container on the current system, keyed by container name */
export const $containerStacks = atom<Record<string, string>>({})

/** Temperature chart filter */
export const $temperatureFilter = atom("")

/** Filter for network monitor charts (compare page and per-system monitor charts) */
export const $monitorFilter = atom("")

/** Fan-speed chart filter */
export const $fanFilter = atom("")

/** Fallback copy to clipboard dialog content */
export const $copyContent = atom("")

/** Direction for localization */
export const $direction = atom<"ltr" | "rtl">("ltr")
