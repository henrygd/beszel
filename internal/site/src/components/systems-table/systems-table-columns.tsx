/** biome-ignore-all lint/correctness/useHookAtTopLevel: Hooks live inside memoized column definitions */
import { plural, t } from "@lingui/core/macro"
import { Trans } from "@lingui/react/macro"
import { useStore } from "@nanostores/react"
import { getPagePath } from "@nanostores/router"
import type { CellContext, ColumnDef, HeaderContext, Row } from "@tanstack/react-table"
import type { ClassValue } from "clsx"
import {
	ArrowUpDownIcon,
	ChevronRightSquareIcon,
	ClockArrowUp,
	ContainerIcon,
	CpuIcon,
	HardDriveIcon,
	type LucideIcon,
	MemoryStickIcon,
	MicrochipIcon,
	PackageIcon,
	ServerIcon,
	TerminalSquareIcon,
	WifiIcon,
} from "lucide-react"
import { atom } from "nanostores"
import { useEffect } from "react"
import { Tooltip, TooltipContent, TooltipTrigger } from "../ui/tooltip"
import { pb } from "@/lib/api"
import { BatteryState, ConnectionType, connectionTypeLabels, MeterState, SystemStatus } from "@/lib/enums"
import { $upSystems, $userSettings } from "@/lib/stores"
import { cn, decimalString, formatBytes, formatTemperature, parseSemVer, secondsToUptimeString } from "@/lib/utils"
import { batteryStateTranslations } from "@/lib/i18n"
import { connectedWiFi, primaryWiFi, primaryWiFiSignal, wifiNetworkName, wifiSignalState } from "@/lib/wifi"
import type { SystemRecord, WiFi } from "@/types"
import AlertButton from "../alerts/alert-button"
import { $router, Link } from "../router"
import { ActionsButton } from "../system-actions-button"
import { Button } from "../ui/button"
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
} from "../ui/icons"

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

type CpuCounts = { cores: number; threads: number }

/** cores and threads from system_details, keyed by system id (systems.info.c is deprecated) */
const $cpuCounts = atom<Record<string, CpuCounts>>({})

/** Loads core and thread counts while the cores column is visible. Refetches when the set of up systems changes. */
export function useLoadCpuCounts(enabled: boolean) {
	useEffect(() => {
		if (!enabled) {
			return
		}
		let upKey = ""
		return $upSystems.subscribe((upSystems) => {
			const key = Object.keys(upSystems).sort().join(",")
			if (!key || key === upKey) {
				return
			}
			upKey = key
			pb.collection("system_details")
				.getFullList<CpuCounts & { id: string }>({ fields: "id,cores,threads", requestKey: "cpu-counts" })
				.then((records) =>
					$cpuCounts.set(Object.fromEntries(records.map(({ id, cores, threads }) => [id, { cores, threads }])))
				)
				.catch(() => {})
		})
	}, [enabled])
}

function getMeterStateByThresholds(value: number, warn = 65, crit = 90): MeterState {
	return value >= crit ? MeterState.Crit : value >= warn ? MeterState.Warn : MeterState.Good
}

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
			name: () => t`System`,
			sortingFn: (a, b) => a.original.name.localeCompare(b.original.name),
			filterFn: (() => {
				let filterInput = ""
				let filterInputLower = ""
				const nameCache = new Map<string, string>()
				const statusTranslations = {
					[SystemStatus.Up]: t`Up`.toLowerCase(),
					[SystemStatus.Down]: t`Down`.toLowerCase(),
					[SystemStatus.Paused]: t`Paused`.toLowerCase(),
				} as const

				// match filter value against name or translated status
				return (row, _, newFilterInput) => {
					const sys = row.original
					if (sys.host.includes(newFilterInput) || sys.info.v?.includes(newFilterInput)) {
						return true
					}
					if (newFilterInput !== filterInput) {
						filterInput = newFilterInput
						filterInputLower = newFilterInput.toLowerCase()
					}
					let nameLower = nameCache.get(sys.name)
					if (nameLower === undefined) {
						nameLower = sys.name.toLowerCase()
						nameCache.set(sys.name, nameLower)
					}
					if (nameLower.includes(filterInputLower)) {
						return true
					}
					const statusLower = statusTranslations[sys.status as keyof typeof statusTranslations]
					return statusLower?.includes(filterInputLower) || false
				}
			})(),
			enableHiding: false,
			invertSorting: false,
			Icon: ServerIcon,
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
			name: () => t`CPU`,
			cell: TableCellWithMeter,
			Icon: CpuIcon,
			header: sortableHeader,
		},
		{
			// sort by threads, which is still sent in info. Cores come from system_details,
			// with the deprecated info.c as a fallback for agents that don't send details
			accessorFn: ({ info }) => info.t || undefined,
			id: "cores",
			name: () => t({ message: "Cores", comment: "Systems table column showing CPU cores / threads" }),
			size: 50,
			Icon: MicrochipIcon,
			header: sortableHeader,
			cell(info) {
				const { id, info: systemInfo } = info.row.original
				const counts = useStore($cpuCounts)[id]
				const cores = counts?.cores || systemInfo.c
				const threads = counts?.threads || systemInfo.t
				if (!threads) {
					return null
				}
				const title = cores
					? `${plural(cores, { one: "# core", other: "# cores" })} / ${plural(threads, { one: "# thread", other: "# threads" })}`
					: plural(threads, { one: "# thread", other: "# threads" })
				return (
					<span className={cn("tabular-nums whitespace-nowrap", viewMode === "table" && "ps-0.5")} title={title}>
						{cores ? `${cores} / ${threads}` : threads}
					</span>
				)
			},
		},
		{
			// accessorKey: "info.mp",
			accessorFn: ({ info }) => info.mp || undefined,
			id: "memory",
			name: () => t`Memory`,
			cell: TableCellWithMeter,
			Icon: MemoryStickIcon,
			header: sortableHeader,
		},
		{
			accessorFn: ({ info }) => info.dp || undefined,
			id: "disk",
			name: () => t`Disk`,
			cell: (info: CellContext<SystemRecord, unknown>) =>
				info.row.original.info.efs ? DiskCellWithMultiple(info) : TableCellWithMeter(info),
			Icon: HardDriveIcon,
			header: sortableHeader,
		},
		{
			accessorFn: ({ info }) => info.g,
			id: "gpu",
			name: () => "GPU",
			cell: (info) => {
				const val = info.getValue() as number | undefined
				if (val === undefined) {
					return null
				}
				return TableCellWithMeter(info)
			},
			Icon: GpuIcon,
			header: sortableHeader,
		},
		{
			id: "loadAverage",
			accessorFn: ({ info }) => info.la?.reduce((acc, curr) => acc + curr, 0),
			name: () => t({ message: "Load Avg", comment: "Short label for load average" }),
			size: 0,
			Icon: HourglassIcon,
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
			name: () => t`Net`,
			size: 0,
			Icon: EthernetIcon,
			header: sortableHeader,
			sortUndefined: "last",
			cell(info) {
				const val = info.getValue() as number | undefined
				if (val === undefined) {
					return null
				}
				const userSettings = useStore($userSettings, { keys: ["unitNet"] })
				const { value, unit } = formatBytes(val, true, userSettings.unitNet, false)
				return (
					<span className="tabular-nums whitespace-nowrap">
						{decimalString(value, value >= 100 ? 1 : 2)} {unit}
					</span>
				)
			},
		},
		{
			accessorFn: ({ info }) => info.dt,
			id: "temp",
			name: () => t({ message: "Temp", comment: "Temperature label in systems table" }),
			size: 50,
			hideSort: true,
			Icon: ThermometerIcon,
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
			name: () => t({ message: "Bat", comment: "Battery label in systems table header" }),
			size: 70,
			Icon: BatteryMediumIcon,
			header: sortableHeader,
			hideSort: true,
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
			name: () => "Wi-Fi",
			size: 80,
			Icon: WifiIcon,
			header: sortableHeader,
			hideSort: true,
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
			label: (n) => plural(n, { one: "# service", other: "# services" }),
			issueLabel: (n) => plural(n, { one: "# failed service", other: "# failed services" }),
		}),
		{
			accessorFn: ({ info }) => info.pu?.[0],
			id: "updates",
			name: () => t`Updates`,
			size: 50,
			Icon: PackageIcon,
			header: sortableHeader,
			hideSort: true,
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
			accessorFn: ({ info }) => info.u || undefined,
			id: "uptime",
			name: () => t`Uptime`,
			size: 50,
			Icon: ClockArrowUp,
			header: sortableHeader,
			hideSort: true,
			cell(info) {
				const uptime = info.getValue() as number
				if (!uptime) {
					return null
				}
				return <span className="tabular-nums whitespace-nowrap">{secondsToUptimeString(uptime)}</span>
			},
		},
		{
			accessorFn: ({ info }) => info.v,
			id: "agent",
			name: () => t`Agent`,
			size: 50,
			Icon: WifiIcon,
			hideSort: true,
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
			// @ts-expect-error
			name: () => t({ message: "Actions", comment: "Table column" }),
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
		name,
		size: 50,
		Icon,
		header: sortableHeader,
		hideSort: true,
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

function sortableHeader(context: HeaderContext<SystemRecord, unknown>) {
	const { column } = context
	// @ts-expect-error
	const { Icon, hideSort, name }: { Icon: React.ElementType; name: () => string; hideSort: boolean } = column.columnDef
	const isSorted = column.getIsSorted()
	return (
		<Button
			variant="ghost"
			className={cn("h-9 px-3 flex duration-50", isSorted && "bg-accent/70 light:bg-accent text-accent-foreground/90")}
			onClick={() => column.toggleSorting(column.getIsSorted() === "asc")}
		>
			{Icon && <Icon className="me-2 size-4" />}
			{name()}
			{hideSort || <ArrowUpDownIcon className="ms-2 size-4" />}
		</Button>
	)
}

function TableCellWithMeter(info: CellContext<SystemRecord, unknown>) {
	const { colorWarn = 65, colorCrit = 90 } = useStore($userSettings, { keys: ["colorWarn", "colorCrit"] })
	const val = Number(info.getValue()) || 0
	const threshold = getMeterStateByThresholds(val, colorWarn, colorCrit)
	const meterClass = cn(
		"h-full",
		(info.row.original.status !== SystemStatus.Up && STATUS_COLORS.paused) ||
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
