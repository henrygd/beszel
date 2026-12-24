import type { AggregationFn, ColumnDef, Row } from "@tanstack/react-table"
import { sortableHeader } from "@/components/ui/data-table-settings"
import { cn, decimalString, formatBytes, hourWithSeconds } from "@/lib/utils"
import type { ContainerRecord } from "@/types"
import { ContainerHealth, ContainerHealthLabels } from "@/lib/enums"
import {
	BoxesIcon,
	CircleArrowUpIcon,
	ClockIcon,
	ContainerIcon,
	CpuIcon,
	HardDriveDownloadIcon,
	HardDriveUploadIcon,
	LayersIcon,
	MemoryStickIcon,
	ServerIcon,
	ShieldCheckIcon,
} from "lucide-react"
import { EthernetIcon, HourglassIcon, SquareArrowRightEnterIcon } from "../ui/icons"
import { Badge } from "../ui/badge"
import { GroupNameCell, soloGroupingValue } from "../ui/table-grouping"
import { plural, t } from "@lingui/core/macro"
import { $allSystemsById, $userSettings } from "@/lib/stores"
import { useStore } from "@nanostores/react"
import { Tooltip, TooltipContent, TooltipTrigger } from "../ui/tooltip"

// Unit names and their corresponding number of seconds for converting docker status strings
const unitSeconds = [
	["s", 1],
	["mi", 60],
	["h", 3600],
	["d", 86400],
	["w", 604800],
	["mo", 2592000],
	["y", 31536000],
] as const
// Convert docker status string to number of seconds ("Up X minutes", "Up X hours", etc.)
function getStatusValue(status: string): number {
	const [_, num, unit = ""] = status.split(" ")
	// Docker uses "a" or "an" instead of "1" for singular units (e.g., "Up a minute", "Up an hour")
	const numValue = num === "a" || num === "an" ? 1 : Number(num)
	if (!Number.isFinite(numValue)) return 0
	for (const [unitName, value] of unitSeconds) {
		if (unit.startsWith(unitName)) {
			return numValue * value
		}
	}
	return 0
}

/**
 * Dot color for a container's state. Matches the hub's crash rule: exit codes 0
 * (clean exit) and 143 (SIGTERM from docker stop) are a normal stop, anything else
 * (including 137, usually an OOM kill) or "Dead" is a crash.
 */
export function getStatusDotClass(status: string): string {
	// Docker reports a paused container as "Up 2 days (Paused)", so check paused before "Up"
	if (status.startsWith("Restarting")) return "bg-yellow-500"
	if (status.includes("(Paused)") || status.startsWith("Created")) return "bg-primary/40"
	if (status.startsWith("Up")) return "bg-green-500"
	const exitCode = /^Exited \((\d+)\)/.exec(status)?.[1]
	if (exitCode === "0" || exitCode === "143") return "bg-primary/40"
	return "bg-red-500"
}

// Health ordered from least to most severe, so a stack shows its worst container
const healthSeverity = [
	ContainerHealth.None,
	ContainerHealth.Healthy,
	ContainerHealth.Starting,
	ContainerHealth.Unhealthy,
]

const worstHealth: AggregationFn<ContainerRecord> = (_columnId, leafRows) => {
	let worst = ContainerHealth.None
	for (const row of leafRows) {
		if (healthSeverity.indexOf(row.original.health) > healthSeverity.indexOf(worst)) {
			worst = row.original.health
		}
	}
	return worst
}

// Undefined instead of zero if no container in the stack reports a value
const sumReported: AggregationFn<ContainerRecord> = (columnId, leafRows) => {
	let sum: number | undefined
	for (const row of leafRows) {
		const value = row.getValue<number | undefined>(columnId)
		if (value !== undefined) {
			sum = (sum ?? 0) + value
		}
	}
	return sum
}

// Stack rows sort by stack name, containers by their own name
const rowName = (row: Row<ContainerRecord>) =>
	row.getIsGrouped() && row.original.stack ? row.original.stack : row.original.name

// A stack sorts by its container with the lowest id. The first one changes when a system refreshes.
const sortRecord = (row: Row<ContainerRecord>) =>
	row.subRows.reduce((lowest, { original }) => (original.id < lowest.id ? original : lowest), row.original)

// A stack on multiple systems sorts by the first system name in alphabetical order
const sortSystemName = (row: Row<ContainerRecord>) => {
	const allSystems = $allSystemsById.get()
	const systemName = (record: ContainerRecord) => allSystems[record.system]?.name ?? ""
	return row.subRows.reduce((first, { original }) => {
		const name = systemName(original)
		return name.localeCompare(first) < 0 ? name : first
	}, systemName(row.original))
}

// Stack rows have no value in columns without an aggregationFn. `sortUndefined: false` keeps the
// table default from ordering them before the sortingFn, which uses the record instead.
export const containerChartCols: ColumnDef<ContainerRecord>[] = [
	{
		id: "name",
		meta: { label: () => t`Name`, Icon: ContainerIcon },
		enableHiding: false,
		sortUndefined: false,
		sortingFn: (a, b) => rowName(a).localeCompare(rowName(b)),
		accessorFn: (record) => record.name,
		header: sortableHeader,
		cell: ({ getValue, row }) => {
			const val = getValue() as string
			const dotClass = getStatusDotClass(row.original.status)
			return (
				<span className="ms-1 flex gap-2 items-center">
					<span className={cn("shrink-0 size-2 rounded-full", dotClass)} />
					<span className="block w-48 min-w-0 truncate" title={val}>
						{val}
					</span>
				</span>
			)
		},
		aggregatedCell: ({ row }) => <GroupNameCell row={row} label={row.original.stack} className="ms-1 w-52" />,
	},
	{
		id: "system",
		meta: { label: () => t`System`, Icon: ServerIcon },
		accessorFn: (record) => record.system,
		sortUndefined: false,
		sortingFn: (a, b) => {
			const primary = sortSystemName(a).localeCompare(sortSystemName(b))
			if (primary !== 0) {
				return primary
			}
			return rowName(a).localeCompare(rowName(b))
		},
		header: sortableHeader,
		cell: ({ getValue }) => {
			const allSystems = useStore($allSystemsById)
			return <div className="ms-1 max-w-40 truncate">{allSystems[getValue() as string]?.name ?? ""}</div>
		},
		aggregatedCell: ({ row }) => {
			const allSystems = useStore($allSystemsById)
			const systemIds = new Set(row.getLeafRows().map((leaf) => leaf.original.system))
			if (systemIds.size === 1) {
				const [systemId] = systemIds
				return <div className="ms-1 max-w-40 truncate">{allSystems[systemId]?.name ?? ""}</div>
			}
			return (
				<div className="ms-1 text-muted-foreground">
					{plural(systemIds.size, { one: "# system", other: "# systems" })}
				</div>
			)
		},
	},
	{
		id: "stack",
		meta: { label: () => t({ message: "Stack", context: "Docker stack" }), Icon: BoxesIcon },
		accessorFn: (record) => record.stack || undefined,
		// Containers without a stack get a group of their own, which the table draws as a plain row
		getGroupingValue: (record) => soloGroupingValue(record.stack, record.id),
		sortingFn: (a, b) => {
			const primary = (a.original.stack ?? "").localeCompare(b.original.stack ?? "")
			if (primary !== 0) {
				return primary
			}
			return a.original.name.localeCompare(b.original.name)
		},
		header: sortableHeader,
		cell: ({ getValue }) => {
			const val = getValue() as string | undefined
			if (!val) {
				return <div className="ms-1.5 text-muted-foreground">-</div>
			}
			return (
				<span className="ms-1.5 max-w-40 block truncate" title={val}>
					{val}
				</span>
			)
		},
	},
	// {
	// 	id: "id",
	// 	accessorFn: (record) => record.id,
	// 	sortingFn: (a, b) => a.original.id.localeCompare(b.original.id),
	// 	header: ({ column }) => <HeaderButton column={column} name="ID" Icon={HashIcon} />,
	// 	cell: ({ getValue }) => {
	// 		return <span className="ms-1.5 me-3 font-mono">{getValue() as string}</span>
	// 	},
	// },
	{
		id: "cpu",
		meta: { label: () => t`CPU`, Icon: CpuIcon },
		accessorFn: (record) => record.cpu,
		aggregationFn: "sum",
		invertSorting: true,
		header: sortableHeader,
		cell: ({ getValue }) => {
			const val = getValue() as number
			return <span className="ms-1 tabular-nums">{`${decimalString(val, val >= 10 ? 1 : 2)}%`}</span>
		},
	},
	{
		id: "memory",
		meta: { label: () => t`Memory`, Icon: MemoryStickIcon },
		accessorFn: (record) => record.memory,
		aggregationFn: "sum",
		invertSorting: true,
		header: sortableHeader,
		cell: ({ getValue }) => {
			const val = getValue() as number
			const formatted = formatBytes(val, false, undefined, true)
			return (
				<span className="ms-1 tabular-nums">{`${decimalString(formatted.value, formatted.value >= 10 ? 1 : 2)} ${formatted.unit}`}</span>
			)
		},
	},
	{
		id: "memoryPct",
		meta: { label: () => t`Memory %`, Icon: MemoryStickIcon },
		// memory is in MiB, the limit in bytes
		accessorFn: (record) => (record.memLimit ? ((record.memory * 1024 * 1024) / record.memLimit) * 100 : undefined),
		invertSorting: true,
		sortUndefined: "last",
		header: sortableHeader,
		cell: ({ getValue }) => {
			const val = getValue() as number | undefined
			if (val === undefined) {
				return <div className="ms-1.5 text-muted-foreground">—</div>
			}
			return <span className="ms-1 tabular-nums">{`${decimalString(val, val >= 10 ? 1 : 2)}%`}</span>
		},
	},
	{
		id: "net",
		meta: { label: () => t`Net`, Icon: EthernetIcon },
		accessorFn: (record) => record.net,
		aggregationFn: "sum",
		invertSorting: true,
		header: sortableHeader,
		minSize: 112,
		cell: ({ getValue }) => {
			const val = getValue() as number
			const formatted = formatBytes(val, true, undefined, false)
			return (
				<div className="ms-1 tabular-nums">{`${decimalString(formatted.value, formatted.value >= 10 ? 1 : 2)} ${formatted.unit}`}</div>
			)
		},
	},
	{
		id: "diskRead",
		meta: { label: () => t`Disk Read`, Icon: HardDriveDownloadIcon },
		accessorFn: (record) => (record.diskIo === true ? (record.diskRead ?? 0) : undefined),
		aggregationFn: sumReported,
		invertSorting: true,
		sortUndefined: "last",
		header: sortableHeader,
		minSize: 124,
		cell: ({ getValue }) => {
			const val = getValue() as number | undefined
			const userSettings = useStore($userSettings, { keys: ["unitDisk"] })
			if (val === undefined) {
				return <div className="ms-1.5 text-muted-foreground">—</div>
			}
			const formatted = formatBytes(val, true, userSettings.unitDisk, false)
			return (
				<div className="ms-1 tabular-nums">{`${decimalString(formatted.value, formatted.value >= 10 ? 1 : 2)} ${formatted.unit}`}</div>
			)
		},
	},
	{
		id: "diskWrite",
		meta: { label: () => t`Disk Write`, Icon: HardDriveUploadIcon },
		accessorFn: (record) => (record.diskIo === true ? (record.diskWrite ?? 0) : undefined),
		aggregationFn: sumReported,
		invertSorting: true,
		sortUndefined: "last",
		header: sortableHeader,
		minSize: 128,
		cell: ({ getValue }) => {
			const val = getValue() as number | undefined
			const userSettings = useStore($userSettings, { keys: ["unitDisk"] })
			if (val === undefined) {
				return <div className="ms-1.5 text-muted-foreground">—</div>
			}
			const formatted = formatBytes(val, true, userSettings.unitDisk, false)
			return (
				<div className="ms-1 tabular-nums">{`${decimalString(formatted.value, formatted.value >= 10 ? 1 : 2)} ${formatted.unit}`}</div>
			)
		},
	},
	{
		id: "health",
		meta: { label: () => t`Health`, Icon: ShieldCheckIcon },
		invertSorting: true,
		accessorFn: (record) => record.health,
		aggregationFn: worstHealth,
		header: sortableHeader,
		minSize: 121,
		cell: ({ getValue }) => {
			const healthValue = getValue() as number
			const healthStatus = ContainerHealthLabels[healthValue] || "Unknown"
			return (
				<Badge variant="outline" className="dark:border-white/12">
					<span
						className={cn("size-2 me-1.5 rounded-full", {
							"bg-green-500": healthValue === ContainerHealth.Healthy,
							"bg-red-500": healthValue === ContainerHealth.Unhealthy,
							"bg-yellow-500": healthValue === ContainerHealth.Starting,
							"bg-zinc-500": healthValue === ContainerHealth.None,
						})}
					></span>
					{healthStatus}
				</Badge>
			)
		},
	},
	{
		id: "ports",
		meta: { label: () => t({ message: "Ports", context: "Container ports" }), Icon: SquareArrowRightEnterIcon },
		accessorFn: (record) => record.ports || undefined,
		header: sortableHeader,
		sortingFn: (a, b) => getPortValue(a.original.ports) - getPortValue(b.original.ports),
		minSize: 147,
		cell: ({ getValue }) => {
			const val = getValue() as string | undefined
			if (!val) {
				return <div className="ms-1.5 text-muted-foreground">-</div>
			}
			const className = "ms-1 w-27 block truncate tabular-nums"
			if (val.length > 14) {
				return (
					<Tooltip>
						<TooltipTrigger className={className}>{val}</TooltipTrigger>
						<TooltipContent>{val}</TooltipContent>
					</Tooltip>
				)
			}
			return <span className={className}>{val}</span>
		},
	},
	{
		id: "image",
		meta: { label: () => t({ message: "Image", context: "Docker image" }), Icon: LayersIcon },
		sortUndefined: false,
		sortingFn: (a, b) => sortRecord(a).image.localeCompare(sortRecord(b).image) || rowName(a).localeCompare(rowName(b)),
		accessorFn: (record) => record.image,
		header: sortableHeader,
		cell: ({ getValue, row }) => {
			const val = getValue() as string
			return (
				<div className="ms-1 flex w-40 min-w-0 items-center gap-2">
					{row.original.updatable && (
						<Tooltip>
							<TooltipTrigger
								className="shrink-0 rounded-sm text-emerald-600 dark:text-emerald-400 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
								aria-label={t({ message: "Image update available", context: "Docker image" })}
								onClick={(event) => event.stopPropagation()}
							>
								<CircleArrowUpIcon className="size-4" aria-hidden="true" />
							</TooltipTrigger>
							<TooltipContent>{t({ message: "Image update available", context: "Docker image" })}</TooltipContent>
						</Tooltip>
					)}
					<span className="min-w-0 flex-1 truncate" title={val}>
						{val}
					</span>
				</div>
			)
		},
	},
	{
		id: "status",
		meta: { label: () => t`Status`, Icon: HourglassIcon },
		accessorFn: (record) => record.status,
		invertSorting: true,
		sortUndefined: false,
		sortingFn: (a, b) =>
			getStatusValue(sortRecord(a).status) - getStatusValue(sortRecord(b).status) ||
			rowName(a).localeCompare(rowName(b)),
		header: sortableHeader,
		cell: ({ getValue }) => {
			return <span className="ms-1 w-25 block truncate">{getValue() as string}</span>
		},
	},
	{
		id: "updated",
		meta: { label: () => t`Updated`, Icon: ClockIcon },
		invertSorting: true,
		accessorFn: (record) => record.updated,
		aggregationFn: "max",
		header: sortableHeader,
		cell: ({ getValue }) => {
			const timestamp = getValue() as number
			return <span className="ms-1 tabular-nums">{hourWithSeconds(new Date(timestamp).toISOString())}</span>
		},
	},
]

/**
 * Convert port string to a number for sorting.
 * Handles formats like "80", "127.0.0.1:80", and "80, 443" (takes the first mapping).
 */
function getPortValue(ports: string | undefined): number {
	if (!ports) {
		return 0
	}
	const first = ports.includes(",") ? ports.substring(0, ports.indexOf(",")) : ports
	const colonIndex = first.lastIndexOf(":")
	const portStr = colonIndex === -1 ? first : first.substring(colonIndex + 1)
	return Number(portStr) || 0
}
