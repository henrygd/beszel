/** biome-ignore-all lint/correctness/useHookAtTopLevel: Hooks live inside memoized column definitions */
import { plural, t } from "@lingui/core/macro"
import { Trans } from "@lingui/react/macro"
import { useStore } from "@nanostores/react"
import { getPagePath } from "@nanostores/router"
import { atom, onMount } from "nanostores"
import type { AggregationFn, CellContext, ColumnDef, Row } from "@tanstack/react-table"
import type { ClassValue } from "clsx"
import {
	AppleIcon,
	ChevronRightSquareIcon,
	ClockArrowUp,
	ClockIcon,
	ContainerIcon,
	CpuIcon,
	HardDriveIcon,
	Layers3Icon,
	type LucideIcon,
	MemoryStickIcon,
	MonitorIcon,
	PackageIcon,
	ServerIcon,
	TerminalSquareIcon,
	WifiIcon,
} from "lucide-react"
import { useEffect } from "react"
import { Tooltip, TooltipContent, TooltipTrigger } from "../ui/tooltip"
import { pb } from "@/lib/api"
import { BatteryState, ConnectionType, connectionTypeLabels, MeterState, Os, SystemStatus } from "@/lib/enums"
import { $upSystems, $userSettings } from "@/lib/stores"
import { sortableHeader } from "@/components/ui/data-table-settings"
import {
	cn,
	decimalString,
	formatBytes,
	formatRelativeTime,
	formatShortDate,
	formatTemperature,
	matchesTableFilter,
	parseSemVer,
	secondsToUptimeString,
} from "@/lib/utils"
import { batteryStateTranslations } from "@/lib/i18n"
import { connectedWiFi, primaryWiFi, primaryWiFiSignal, wifiNetworkName, wifiSignalState } from "@/lib/wifi"
import type { SystemRecord, WiFi } from "@/types"
import AlertButton from "../alerts/alert-button"
import { $router, Link } from "../router"
import { getDistro } from "../ui/distro-icons"
import { ActionsButton } from "../system-actions-button"
import { SystemTags } from "../tags/tag-badge"
import { getUngroupedTags, TagGroupBar, TagGroupLabel } from "../tags/tag-group-label"
import {
	BatteryMediumIcon,
	EthernetIcon,
	GpuIcon,
	HourglassIcon,
	ThermometerIcon,
	WebSocketIcon,
	BatteryHighIcon,
	BatteryLowIcon,
	PlugChargingIcon,
	BatteryFullIcon,
	FreeBsdIcon,
	OpenBsdIcon,
	TuxIcon,
	WindowsIcon,
} from "../ui/icons"

const OS_INFO = {
	[Os.Linux]: { Icon: TuxIcon, name: "Linux" },
	[Os.Darwin]: { Icon: AppleIcon, name: "macOS" },
	[Os.Windows]: { Icon: WindowsIcon, name: "Windows" },
	[Os.FreeBSD]: { Icon: FreeBsdIcon, name: "FreeBSD" },
	[Os.OpenBSD]: { Icon: OpenBsdIcon, name: "OpenBSD" },
} as const

type OsDetails = { os: Os; os_name: string }

/** os and os_name from system_details, keyed by system id (systems.info.os is deprecated) */
const $osDetails = atom<Record<string, OsDetails>>({})

/** Name shown for a system's OS, e.g. "Debian GNU/Linux 12", or just "Linux" if the agent doesn't report os_name */
function getOsName({ info }: SystemRecord, details?: OsDetails): string | undefined {
	// fall back to the deprecated info.os for agents older than 0.19.0
	const os = details?.os ?? info.os
	return details?.os_name || (os === undefined ? undefined : OS_INFO[os]?.name)
}

/** Loads and returns OS details for the OS column; refetches when the set of connected systems changes. */
export function useLoadOsDetails() {
	const upSystems = useStore($upSystems)
	const upKey = Object.keys(upSystems).sort().join(",")
	useEffect(() => {
		if (!upKey) {
			return
		}
		pb.collection("system_details")
			.getFullList<OsDetails & { id: string }>({ fields: "id,os,os_name", requestKey: "os-details" })
			.then((records) => $osDetails.set(Object.fromEntries(records.map(({ id, ...details }) => [id, details]))))
			.catch(() => {})
	}, [upKey])
	return useStore($osDetails)
}

const STATUS_COLORS = {
	[SystemStatus.Up]: "bg-green-500",
	[SystemStatus.Down]: "bg-red-500",
	[SystemStatus.Paused]: "bg-primary/40",
	[SystemStatus.Pending]: "bg-yellow-500",
} as const

/** Rank of the updates dot color for sorting: 2 security (red), 1 regular (yellow), 0 up to date (green), -1 no data */
function getUpdatesRank(pu: SystemRecord["info"]["pu"]): number {
	if (!pu) {
		return -1
	}
	const [total, security = 0] = pu
	return security > 0 ? 2 : total > 0 ? 1 : 0
}

function getMeterStateByThresholds(value: number, warn = 65, crit = 90): MeterState {
	return value >= crit ? MeterState.Crit : value >= warn ? MeterState.Warn : MeterState.Good
}

/** Data younger than two hub update intervals (60s each) counts as current */
const lastSeenFreshSeconds = 120

/** Current time, updated every 30 seconds while a component is subscribed */
const $now = atom(Date.now())
onMount($now, () => {
	$now.set(Date.now())
	const id = setInterval(() => $now.set(Date.now()), 30_000)
	return () => clearInterval(id)
})

/**
 * @param viewMode - "table" or "grid"
 * @returns - Column definitions for the systems table
 */
export function SystemsTableColumns(viewMode: "table" | "grid"): ColumnDef<SystemRecord>[] {
	return [
		{
			// size: 200,
			size: 100,
			minSize: 0,
			accessorKey: "name",
			id: "system",
			meta: { label: () => t`System`, Icon: ServerIcon },
			sortingFn: (a, b) => a.original.name.localeCompare(b.original.name),
			filterFn: (() => {
				const statusTranslations = {
					[SystemStatus.Up]: t`Up`,
					[SystemStatus.Down]: t`Down`,
					[SystemStatus.Paused]: t`Paused`,
				} as const

				// match filter value against name, host, agent version, translated status, or tags
				return (row, _, filterValue) => {
					const sys = row.original
					return matchesTableFilter(
						filterValue,
						sys.name,
						sys.host,
						sys.info.v,
						statusTranslations[sys.status as keyof typeof statusTranslations],
						...(sys.tags ?? [])
					)
				}
			})(),
			enableHiding: false,
			invertSorting: false,
			aggregatedCell: ({ row }) => (
				<>
					<TagGroupBar tag={String(row.groupingValue)} />
					<TagGroupLabel row={row} className="md:ps-1" />
				</>
			),
			cell: (info) => {
				const { name, id } = info.row.original
				const linkUrl = getPagePath($router, "system", { id })

				return (
					<>
						<span className="flex gap-2 items-center font-medium text-sm text-nowrap md:ps-1">
							<IndicatorDot system={info.row.original} />
							<Link
								href={linkUrl}
								tabIndex={-1}
								className="relative block max-w-48 truncate z-10"
								onMouseEnter={(e) => {
									// set title on hover if text is truncated to show full name
									const a = e.currentTarget
									if (a.scrollWidth > a.clientWidth) {
										a.title = name
									} else {
										a.removeAttribute("title")
									}
								}}
							>
								{name}
							</Link>
							{viewMode === "table" && (
								// hidden on phones, where they would push the other columns out of view
								<SystemTags tags={getUngroupedTags(info.row)} max={3} compact className="font-normal max-sm:hidden" />
							)}
						</span>
						<Link href={linkUrl} className="inset-0 absolute size-full" aria-label={name}></Link>
					</>
				)
			},
			header: sortableHeader,
		},
		{
			accessorFn: ({ info }) => info.cpu || undefined,
			id: "cpu",
			meta: { label: () => t`CPU`, Icon: CpuIcon },
			cell: TableCellWithMeter,
			aggregationFn: meanOfUpSystems,
			aggregatedCell: AggregatedMeterCell,
			header: sortableHeader,
		},
		{
			// accessorKey: "info.mp",
			accessorFn: ({ info }) => info.mp || undefined,
			id: "memory",
			meta: { label: () => t`Memory`, Icon: MemoryStickIcon },
			cell: TableCellWithMeter,
			aggregationFn: meanOfUpSystems,
			aggregatedCell: AggregatedMeterCell,
			header: sortableHeader,
		},
		{
			accessorFn: ({ info }) => info.sp,
			id: "swap",
			meta: { label: () => t`Swap`, Icon: Layers3Icon },
			// missing for systems without swap and in records saved by older hubs
			sortUndefined: "last",
			cell: (info) => (info.getValue() === undefined ? null : <TableCellWithMeter {...info} />),
			aggregationFn: meanOfUpSystems,
			aggregatedCell: AggregatedMeterCell,
			header: sortableHeader,
		},
		{
			accessorFn: ({ info }) => info.dp || undefined,
			id: "disk",
			meta: { label: () => t`Disk`, Icon: HardDriveIcon },
			cell: (info: CellContext<SystemRecord, unknown>) =>
				info.row.original.info.efs ? DiskCellWithMultiple(info) : TableCellWithMeter(info),
			aggregationFn: meanOfUpSystems,
			aggregatedCell: AggregatedMeterCell,
			header: sortableHeader,
		},
		{
			accessorFn: ({ info }) => info.g,
			id: "gpu",
			meta: { label: () => "GPU", Icon: GpuIcon },
			cell: (info) => {
				const val = info.getValue() as number | undefined
				if (val === undefined) {
					return null
				}
				return TableCellWithMeter(info)
			},
			header: sortableHeader,
		},
		{
			id: "loadAverage",
			accessorFn: ({ info }) => info.la?.reduce((acc, curr) => acc + curr, 0),
			meta: { label: () => t({ message: "Load Avg", comment: "Short label for load average" }), Icon: HourglassIcon },
			size: 0,
			header: sortableHeader,
			cell(info: CellContext<SystemRecord, unknown>) {
				const { info: sysInfo, status } = info.row.original
				const { major, minor } = parseSemVer(sysInfo.v)
				const { colorWarn = 65, colorCrit = 90 } = useStore($userSettings, { keys: ["colorWarn", "colorCrit"] })
				const loadAverages = sysInfo.la || []

				const max = Math.max(...loadAverages)
				if (max === 0 && (status === SystemStatus.Paused || (major < 1 && minor < 13))) {
					return null
				}

				const normalizedLoad = max / (sysInfo.t ?? 1)
				const threshold = getMeterStateByThresholds(normalizedLoad * 100, colorWarn, colorCrit)

				return (
					<div className="flex items-center gap-[.35em] w-full tabular-nums tracking-tight">
						<span
							className={cn("inline-block size-2 rounded-full me-0.5", {
								[STATUS_COLORS[SystemStatus.Up]]: threshold === MeterState.Good,
								[STATUS_COLORS[SystemStatus.Pending]]: threshold === MeterState.Warn,
								[STATUS_COLORS[SystemStatus.Down]]: threshold === MeterState.Crit,
								[STATUS_COLORS[SystemStatus.Paused]]: status !== SystemStatus.Up,
							})}
						/>
						{loadAverages?.map((la, i) => (
							<span key={i}>{decimalString(la, la >= 10 ? 1 : 2)}</span>
						))}
					</div>
				)
			},
		},
		{
			accessorFn: ({ info, status }) => (status !== SystemStatus.Up ? undefined : info.bb),
			id: "net",
			meta: { label: () => t`Network`, Icon: EthernetIcon },
			size: 0,
			header: sortableHeader,
			sortUndefined: "last",
			cell(info) {
				const userSettings = useStore($userSettings, { keys: ["unitNet"] })
				const row = info.row.original
				if (row.status !== SystemStatus.Up) {
					return null
				}
				const { bs, br, bb } = row.info
				const format = (bytes: number) => {
					const { value, unit } = formatBytes(bytes, true, userSettings.unitNet, false)
					return `${decimalString(value, value >= 100 ? 1 : 2)} ${unit}`
				}
				// one-letter unit (5.8K) so both directions fit in the width of the header
				const formatCompact = (bytes: number) => {
					const { value, unit } = formatBytes(bytes, true, userSettings.unitNet, false)
					return (
						<>
							{value >= 100 ? Math.round(value) : decimalString(value, 1)}
							<span className="text-muted-foreground">{unit[0]}</span>
						</>
					)
				}
				// the hub always sets both (zero included), so they are only missing on records saved by older hubs
				if (bs !== undefined && br !== undefined) {
					return (
						<Link
							tabIndex={-1}
							href={getPagePath($router, "system", { id: row.id })}
							className="relative z-10 flex w-fit gap-1 tabular-nums whitespace-nowrap"
							title={`↑ ${format(bs)}  ↓ ${format(br)}`}
						>
							{/* min width keeps the download arrows aligned between rows */}
							<span className="min-w-[3.75em]">
								<span className="text-muted-foreground">↑</span> {formatCompact(bs)}
							</span>
							<span>
								<span className="text-muted-foreground">↓</span> {formatCompact(br)}
							</span>
						</Link>
					)
				}
				if (bb === undefined) {
					return null
				}
				return <span className="tabular-nums whitespace-nowrap">{format(bb)}</span>
			},
		},
		{
			accessorFn: ({ info }) => info.dt,
			id: "temp",
			meta: {
				label: () => t({ message: "Temp", comment: "Temperature label in systems table" }),
				Icon: ThermometerIcon,
				hideSortIcon: true,
			},
			size: 50,
			header: sortableHeader,
			cell(info) {
				const val = info.getValue() as number
				const userSettings = useStore($userSettings, { keys: ["unitTemp"] })
				if (!val) {
					return null
				}
				const { value, unit } = formatTemperature(val, userSettings.unitTemp)
				return (
					<span className={cn("tabular-nums whitespace-nowrap", viewMode === "table" && "ps-0.5")}>
						{decimalString(value, value >= 100 ? 1 : 2)} {unit}
					</span>
				)
			},
		},
		{
			accessorFn: ({ info }) => info.bat?.[0],
			id: "battery",
			meta: {
				label: () => t({ message: "Bat", comment: "Battery label in systems table header" }),
				Icon: BatteryMediumIcon,
				hideSortIcon: true,
			},
			size: 70,
			header: sortableHeader,
			cell(info) {
				const [pct, state] = info.row.original.info.bat ?? []
				if (pct === undefined) {
					return null
				}

				let Icon = PlugChargingIcon
				let iconColor = "text-muted-foreground"

				if (state !== BatteryState.Charging) {
					if (pct < 25) {
						iconColor = pct < 11 ? "text-red-500" : "text-yellow-500"
						Icon = BatteryLowIcon
					} else if (pct < 75) {
						Icon = BatteryMediumIcon
					} else if (pct < 95) {
						Icon = BatteryHighIcon
					} else {
						Icon = BatteryFullIcon
					}
				}

				const stateLabel =
					state !== undefined ? (batteryStateTranslations[state as BatteryState]?.() ?? undefined) : undefined

				return (
					<Link
						tabIndex={-1}
						href={getPagePath($router, "system", { id: info.row.original.id })}
						className="flex items-center gap-1 tabular-nums tracking-tight relative z-10"
						title={stateLabel}
					>
						<Icon className={cn("size-3.5", iconColor)} />
						<span className="min-w-10">{pct}%</span>
					</Link>
				)
			},
		},
		{
			accessorFn: primaryWiFiSignal,
			id: "wifi",
			meta: { label: () => "Wi-Fi", Icon: WifiIcon, hideSortIcon: true },
			size: 80,
			header: sortableHeader,
			sortUndefined: "last",
			cell(info) {
				const connections = connectedWiFi(info.row.original)
				const primary = primaryWiFi(connections)
				if (!primary) {
					return null
				}
				const displayedConnections = viewMode === "table" ? [primary] : connections
				return (
					<Tooltip>
						<TooltipTrigger asChild>
							<Link
								href={getPagePath($router, "system", { id: info.row.original.id })}
								tabIndex={-1}
								className="flex flex-col gap-0.5 min-w-0 py-1 relative z-10"
							>
								{displayedConnections.map(([id, wifi]) => (
									<WiFiSignal key={id} wifi={wifi} />
								))}
								{viewMode === "table" && connections.length > 1 && (
									<span className="text-xs text-muted-foreground">+{connections.length - 1}</span>
								)}
							</Link>
						</TooltipTrigger>
						<TooltipContent side="right" className="max-w-xs pb-2">
							<div className="grid gap-1">
								{connections.map(([id, wifi]) => (
									<div key={id} className="grid gap-0.5">
										<div className="text-[0.65rem] max-w-40 text-muted-foreground uppercase tracking-wide truncate">
											{id}
										</div>
										<div className="flex gap-2 items-center text-xs">
											<WiFiSignal wifi={wifi} className="shrink-0" />
											{(wifi.s || wifi.p) && <span className="truncate max-w-40">{wifiNetworkName(wifi)}</span>}
											{wifi.a && (
												<span className="text-muted-foreground whitespace-nowrap">
													<Trans>AP · client avg</Trans>
												</span>
											)}
										</div>
									</div>
								))}
							</div>
						</TooltipContent>
					</Tooltip>
				)
			},
		},
		issueCountColumn({
			id: "containers",
			key: "cn",
			name: () => t`Containers`,
			Icon: ContainerIcon,
			label: (n) => plural(n, { one: "# container", other: "# containers" }),
			// unhealthy running containers plus crashed stopped ones
			issueLabel: (n) => plural(n, { one: "# container with issues", other: "# containers with issues" }),
		}),
		issueCountColumn({
			id: "services",
			key: "sv",
			name: () => t`Services`,
			Icon: TerminalSquareIcon,
			label: (totalCount) => plural(totalCount, { one: "# service", other: "# services" }),
			issueLabel: (numFailed) => plural(numFailed, { one: "# failed service", other: "# failed services" }),
		}),
		{
			accessorFn: ({ info }) => info.pu?.[0],
			id: "updates",
			meta: { label: () => t`Updates`, Icon: PackageIcon, hideSortIcon: true },
			size: 50,
			header: sortableHeader,
			sortingFn: (a, b) => {
				// sort priorities: 1) dot color (security > regular > up to date), 2) total updates
				const puA = a.original.info.pu
				const puB = b.original.info.pu
				const rankA = getUpdatesRank(puA)
				const rankB = getUpdatesRank(puB)
				if (rankA !== rankB) {
					return rankA - rankB
				}
				return (puA?.[0] ?? 0) - (puB?.[0] ?? 0)
			},
			cell(info) {
				const sys = info.row.original
				if (!sys.info.pu) {
					return null
				}
				const [total, security = 0] = sys.info.pu
				return (
					<span className="tabular-nums whitespace-nowrap flex gap-1.5 items-center">
						<span
							className={cn("block size-2 rounded-full", {
								[STATUS_COLORS[SystemStatus.Down]]: security > 0,
								[STATUS_COLORS[SystemStatus.Pending]]: security === 0 && total > 0,
								[STATUS_COLORS[SystemStatus.Up]]: total === 0,
								[STATUS_COLORS[SystemStatus.Paused]]: sys.status !== SystemStatus.Up,
							})}
						/>
						{total === 0 ? t`Up to date` : plural(total, { one: "# update", other: "# updates" })}
					</span>
				)
			},
		},
		{
			accessorFn: (system) => getOsName(system, $osDetails.get()[system.id]),
			id: "os",
			meta: { label: () => t`OS`, Icon: MonitorIcon, hideSortIcon: true },
			sortingFn: "alphanumeric",
			invertSorting: false,
			size: 30,
			header: sortableHeader,
			cell(info) {
				const { id, info: systemInfo } = info.row.original
				const details = useStore($osDetails)[id]
				const osName = details?.os_name
				const os = details?.os ?? systemInfo.os
				const distro = os === Os.Linux ? getDistro(osName) : undefined
				const Icon = (distro ?? OS_INFO[os])?.Icon
				if (!Icon) {
					return null
				}
				const name = getOsName(info.row.original, details)
				if (viewMode === "grid") {
					return (
						<span className="flex gap-1.5 items-center min-w-0">
							<Icon className="size-4 shrink-0 opacity-75" /> <span className="truncate">{name}</span>
						</span>
					)
				}
				return (
					<Tooltip delayDuration={100}>
						<TooltipTrigger asChild>
							<span className="flex relative z-10 w-fit mx-auto">
								<Icon className="size-5 opacity-75" aria-label={name} />
							</span>
						</TooltipTrigger>
						<TooltipContent>{name}</TooltipContent>
					</Tooltip>
				)
			},
		},
		{
			accessorFn: ({ info }) => info.u || undefined,
			id: "uptime",
			meta: { label: () => t`Uptime`, Icon: ClockArrowUp, hideSortIcon: true },
			size: 50,
			header: sortableHeader,
			cell(info) {
				const uptime = info.getValue() as number
				if (!uptime) {
					return null
				}
				return <span className="tabular-nums whitespace-nowrap">{secondsToUptimeString(uptime)}</span>
			},
		},
		{
			accessorFn: ({ info }) => info.ls || undefined,
			id: "lastSeen",
			meta: { label: () => t`Last Seen`, Icon: ClockIcon, hideSortIcon: true },
			size: 50,
			header: sortableHeader,
			cell(info) {
				const lastSeen = info.getValue() as number | undefined
				// Re-render on a timer so the relative time keeps counting up when no new data arrives
				const now = useStore($now)
				if (!lastSeen) {
					return null
				}
				const ageSeconds = Math.max(0, Math.floor(now / 1000) - lastSeen)
				const fresh = ageSeconds < lastSeenFreshSeconds
				return (
					<Tooltip>
						<TooltipTrigger asChild>
							<span className="relative z-10 tabular-nums whitespace-nowrap cursor-default">
								{formatRelativeTime(fresh ? 0 : ageSeconds)}
							</span>
						</TooltipTrigger>
						<TooltipContent>
							<p>{formatShortDate(new Date(lastSeen * 1000).toISOString())}</p>
						</TooltipContent>
					</Tooltip>
				)
			},
		},
		{
			accessorFn: ({ info }) => info.v,
			id: "agent",
			meta: { label: () => t`Agent`, Icon: WifiIcon, hideSortIcon: true },
			size: 50,
			header: sortableHeader,
			cell(info) {
				const version = info.getValue() as string
				if (!version) {
					return null
				}
				const system = info.row.original
				let color = "text-red-500"
				if (system.status === SystemStatus.Up) {
					color = version === globalThis.BESZEL.HUB_VERSION ? "text-green-500" : "text-yellow-500"
				} else if (system.status === SystemStatus.Paused) {
					color = "text-primary/40"
				}
				return (
					<Link
						href={getPagePath($router, "system", { id: system.id })}
						className={cn(
							"flex gap-1.5 items-center md:pe-5 tabular-nums relative z-10",
							viewMode === "table" && "ps-0.5"
						)}
						tabIndex={-1}
						title={connectionTypeLabels[system.info.ct as ConnectionType]}
						role="none"
					>
						{system.info.ct === ConnectionType.WebSocket && (
							<WebSocketIcon className={cn("size-3 pointer-events-none", color)} />
						)}
						{system.info.ct === ConnectionType.SSH && (
							<ChevronRightSquareIcon className={cn("size-3 pointer-events-none", color)} />
						)}
						{!system.info.ct && <IndicatorDot system={system} className={cn(color, "bg-current mx-0.5")} />}
						<span className="truncate max-w-14">{info.getValue() as string}</span>
					</Link>
				)
			},
		},
		{
			id: "actions",
			meta: { label: () => t({ message: "Actions", comment: "Table column" }) },
			size: 50,
			cell: ({ row }) => (
				<div className="relative z-10 flex justify-end items-center gap-1 -ms-3">
					<AlertButton system={row.original} />
					<ActionsButton system={row.original} />
				</div>
			),
		},
	] as ColumnDef<SystemRecord>[]
}

/**
 * Column for a `[total, numWithIssues]` count in system info (e.g. services, containers).
 * Shows a yellow dot and a tooltip linking to the system when any item has an issue.
 */
function issueCountColumn({
	id,
	key,
	name,
	Icon,
	label,
	issueLabel,
}: {
	id: string
	key: "sv" | "cn"
	name: () => string
	Icon: LucideIcon
	label: (count: number) => string
	issueLabel: (count: number) => string
}) {
	return {
		accessorFn: ({ info }: SystemRecord) => info[key]?.[0],
		id,
		meta: { label: name, Icon, hideSortIcon: true },
		size: 50,
		header: sortableHeader,
		sortingFn: (a: Row<SystemRecord>, b: Row<SystemRecord>) => {
			// sort priorities: 1) has items with issues (dot color), 2) total items
			const [totalA, issuesA] = a.original.info[key] ?? [0, 0]
			const [totalB, issuesB] = b.original.info[key] ?? [0, 0]
			const hasIssuesA = issuesA > 0 ? 1 : 0
			const hasIssuesB = issuesB > 0 ? 1 : 0
			if (hasIssuesA !== hasIssuesB) {
				return hasIssuesA - hasIssuesB
			}
			return totalA - totalB
		},
		cell(info: CellContext<SystemRecord, unknown>) {
			const sys = info.row.original
			const [total, numIssues] = sys.info[key] ?? [0, 0]
			// Issues can exist without a total (e.g. only crashed, stopped containers)
			if (sys.status !== SystemStatus.Up || (total === 0 && numIssues === 0)) {
				return null
			}
			const content = (
				<span className="tabular-nums whitespace-nowrap flex gap-1.5 items-center">
					<span
						className={cn("block size-2 rounded-full", {
							[STATUS_COLORS.pending]: numIssues > 0,
							[STATUS_COLORS.up]: numIssues === 0,
						})}
					/>
					{label(total)}
				</span>
			)
			if (numIssues === 0) {
				return content
			}
			return (
				<Tooltip>
					<TooltipTrigger asChild>
						<Link
							href={getPagePath($router, "system", { id: sys.id })}
							tabIndex={-1}
							className="relative z-10 w-fit block"
						>
							{content}
						</Link>
					</TooltipTrigger>
					<TooltipContent>{issueLabel(numIssues)}</TooltipContent>
				</Tooltip>
			)
		},
	}
}

/** Average of a column over the systems in a tag group that are up, or null if none report it */
const meanOfUpSystems: AggregationFn<SystemRecord> = (columnId, leafRows) => {
	let sum = 0
	let count = 0
	for (const row of leafRows) {
		const value = row.getValue(columnId)
		if (row.original.status === SystemStatus.Up && typeof value === "number") {
			sum += value
			count++
		}
	}
	return count ? sum / count : null
}

/**
 * Meter for a tag group's average, empty if no system in the group reports the value. Only shown
 * while the group is collapsed, so an expanded group's row reads as a header for its systems.
 */
function AggregatedMeterCell(info: CellContext<SystemRecord, unknown>) {
	// rendered as an element so its hooks don't depend on whether the value is set
	return info.row.getIsExpanded() || info.getValue() == null ? null : <TableCellWithMeter {...info} />
}

function TableCellWithMeter(info: CellContext<SystemRecord, unknown>) {
	const { colorWarn = 65, colorCrit = 90 } = useStore($userSettings, { keys: ["colorWarn", "colorCrit"] })
	const val = Number(info.getValue()) || 0
	const threshold = getMeterStateByThresholds(val, colorWarn, colorCrit)
	const meterClass = cn(
		"h-full",
		// a tag group's average only includes systems that are up
		(!info.row.getIsGrouped() && info.row.original.status !== SystemStatus.Up && STATUS_COLORS.paused) ||
			(threshold === MeterState.Good && STATUS_COLORS.up) ||
			(threshold === MeterState.Warn && STATUS_COLORS.pending) ||
			STATUS_COLORS.down
	)
	return (
		<div className="flex gap-2 items-center tabular-nums tracking-tight w-full min-w-0">
			<span className="min-w-8 shrink-0">{decimalString(val, val >= 10 ? 1 : 2)}%</span>
			<span className="flex-1 min-w-8 grid bg-muted h-[1em] rounded-sm overflow-hidden">
				<span className={meterClass} style={{ width: `${val}%` }}></span>
			</span>
		</div>
	)
}

function DiskCellWithMultiple(info: CellContext<SystemRecord, unknown>) {
	const { colorWarn = 65, colorCrit = 90 } = useStore($userSettings, { keys: ["colorWarn", "colorCrit"] })
	const { info: sysInfo, status, id } = info.row.original
	const extraFs = Object.entries(sysInfo.efs ?? {})
	const rootDiskPct = sysInfo.dp
	const rootDiskName = sysInfo.rdn

	extraFs.sort((a, b) => a[0].localeCompare(b[0]))

	function getIndicatorColor(pct: number) {
		const threshold = getMeterStateByThresholds(pct, colorWarn, colorCrit)
		return (
			(status !== SystemStatus.Up && STATUS_COLORS.paused) ||
			(threshold === MeterState.Good && STATUS_COLORS.up) ||
			(threshold === MeterState.Warn && STATUS_COLORS.pending) ||
			STATUS_COLORS.down
		)
	}

	function getMeterClass(pct: number) {
		return cn("h-full", getIndicatorColor(pct))
	}

	// Extra disk indicators (max 3 dots - one per state if any disk exists in range)
	const stateColors = [STATUS_COLORS.up, STATUS_COLORS.pending, STATUS_COLORS.down]
	const extraDiskIndicators =
		status !== SystemStatus.Up
			? []
			: [...new Set(extraFs.map(([, pct]) => getMeterStateByThresholds(pct, colorWarn, colorCrit)))]
					.sort()
					.map((state) => stateColors[state])

	return (
		<Tooltip>
			<TooltipTrigger asChild>
				<Link
					href={getPagePath($router, "system", { id })}
					tabIndex={-1}
					className="flex flex-col gap-0.5 w-full relative z-10"
				>
					<div className="flex gap-2 items-center tabular-nums tracking-tight">
						<span className="min-w-8 shrink-0">{decimalString(rootDiskPct, rootDiskPct >= 10 ? 1 : 2)}%</span>
						<span className="flex-1 min-w-8 flex items-center gap-0.5 px-1 justify-end bg-muted h-[1em] rounded-sm overflow-hidden relative">
							{/* Root disk */}
							<span
								className={cn("absolute inset-0", getMeterClass(rootDiskPct))}
								style={{ width: `${rootDiskPct}%` }}
							></span>
							{/* Extra disk indicators */}
							{extraDiskIndicators.map((color) => (
								<span
									key={color}
									className={cn("size-1.5 rounded-full shrink-0 outline-[0.5px] outline-muted", color)}
								/>
							))}
						</span>
					</div>
				</Link>
			</TooltipTrigger>
			<TooltipContent side="right" className="max-w-xs pb-2">
				<div className="grid gap-1">
					<div className="grid gap-0.5">
						<div className="text-[0.65rem] max-w-40 text-muted-foreground uppercase tracking-wide truncate tabular-nums">
							{rootDiskName ?? <Trans context="Root disk label">Root</Trans>}
						</div>
						<div className="flex gap-2 items-center tabular-nums text-xs">
							<span className="min-w-7">{decimalString(rootDiskPct, rootDiskPct >= 10 ? 1 : 2)}%</span>
							<span className="flex-1 min-w-12 grid bg-muted h-2.5 rounded-sm overflow-hidden">
								<span className={getMeterClass(rootDiskPct)} style={{ width: `${rootDiskPct}%` }}></span>
							</span>
						</div>
					</div>
					{extraFs.map(([name, pct]) => {
						return (
							<div key={name} className="grid gap-0.5">
								<div className="text-[0.65rem] max-w-40 text-muted-foreground uppercase tracking-wide truncate">
									{name}
								</div>
								<div className="flex gap-2 items-center tabular-nums text-xs">
									<span className="min-w-7">{decimalString(pct, pct >= 10 ? 1 : 2)}%</span>
									<span className="flex-1 min-w-12 grid bg-muted h-2.5 rounded-sm overflow-hidden">
										<span className={getMeterClass(pct)} style={{ width: `${pct}%` }}></span>
									</span>
								</div>
							</div>
						)
					})}
				</div>
			</TooltipContent>
		</Tooltip>
	)
}

function WiFiSignal({ wifi, className }: { wifi: WiFi; className?: ClassValue }) {
	const state = wifi.r === undefined ? undefined : wifiSignalState(wifi.r)
	return (
		<span className={cn("flex items-center gap-1.5 tabular-nums whitespace-nowrap", className)}>
			<span
				className={cn("block size-2 rounded-full shrink-0", {
					[STATUS_COLORS[SystemStatus.Up]]: state === MeterState.Good,
					[STATUS_COLORS[SystemStatus.Pending]]: state === MeterState.Warn,
					[STATUS_COLORS[SystemStatus.Down]]: state === MeterState.Crit,
					[STATUS_COLORS[SystemStatus.Paused]]: state === undefined,
				})}
			/>
			{wifi.r === undefined ? t`Unknown` : `${wifi.r} dBm`}
		</span>
	)
}

export function IndicatorDot({ system, className }: { system: SystemRecord; className?: ClassValue }) {
	className ||= STATUS_COLORS[system.status as keyof typeof STATUS_COLORS] || ""
	return (
		<span
			className={cn("shrink-0 size-2 rounded-full", className)}
			// style={{ marginBottom: "-1px" }}
		/>
	)
}
