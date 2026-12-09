import type { CellContext, Column, ColumnDef, Row } from "@tanstack/react-table"
import { Button } from "@/components/ui/button"
import { cn, copyToClipboard, decimalString, formatMicroseconds, hourWithSeconds } from "@/lib/utils"
import {
	GlobeIcon,
	TimerIcon,
	WifiOffIcon,
	Trash2Icon,
	ArrowLeftRightIcon,
	MoreHorizontalIcon,
	ServerIcon,
	ClockIcon,
	RefreshCwIcon,
	PenBoxIcon,
	PauseCircleIcon,
	PlayCircleIcon,
	CopyIcon,
	ShieldCheckIcon,
	ShieldOffIcon,
	Layers2Icon,
	TagIcon,
} from "lucide-react"
import { t } from "@lingui/core/macro"
import type { NetworkMonitorRecord, SystemRecord } from "@/types"
import {
	DropdownMenu,
	DropdownMenuContent,
	DropdownMenuItem,
	DropdownMenuSeparator,
	DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { Plural, Trans } from "@lingui/react/macro"
import { $allSystemsById } from "@/lib/stores"
import { useStore } from "@nanostores/react"
import { SystemStatus } from "@/lib/enums"
import { Checkbox } from "@/components/ui/checkbox"
import { useMemo } from "react"
import { formatBulkMonitorLine } from "@/components/network-monitors-table/monitor-dialog"
import { Badge } from "../ui/badge"
import {
	getCertDaysLeft,
	getCertExpiryLevel,
	getMonitorProtocolLabel,
	getMonitorTarget,
} from "@/lib/network-monitor-utils"

const certExpiryDotColors = { ok: "bg-green-500", warning: "bg-yellow-500", critical: "bg-red-500" }

declare module "@tanstack/react-table" {
	interface ColumnMeta<TData, TValue> {
		label?: string
	}
}

const protocolColors: Record<string, string> = {
	icmp: "bg-blue-500/15! text-blue-600 dark:text-blue-400",
	tcp: "bg-purple-500/15! text-purple-600 dark:text-purple-400",
	http: "bg-teal-500/15! text-teal-700 dark:text-teal-400",
	https: "bg-green-500/15! text-green-700 dark:text-green-400",
	dns: "bg-amber-500/15! text-amber-600 dark:text-amber-400",
	// HTTP monitors that skip TLS certificate verification
	insecure: "bg-orange-500/15! text-orange-600 dark:text-orange-400",
}

const SYSTEM_STATUS_COLORS = {
	[SystemStatus.Up]: "bg-green-500",
	[SystemStatus.Down]: "bg-red-500",
	[SystemStatus.Paused]: "bg-primary/40",
	[SystemStatus.Pending]: "bg-yellow-500",
} as const

/**
 * A monitor is considered muted if it's disabled or if its associated system is not up.
 */
const isMuted = (record: NetworkMonitorRecord, systemRecord: SystemRecord | undefined) =>
	!record.enabled || systemRecord?.status !== SystemStatus.Up

export function getMonitorColumns({
	separateNameColumn,
	onEdit,
	onDelete,
	onSetEnabled,
}: {
	separateNameColumn: boolean
	onEdit?: (monitor: NetworkMonitorRecord) => void
	onDelete?: (monitors: NetworkMonitorRecord[]) => void | Promise<void>
	onSetEnabled?: (monitors: NetworkMonitorRecord[], enabled: boolean) => void | Promise<void>
}): ColumnDef<NetworkMonitorRecord>[] {
	const targetSortValue = (row: Row<NetworkMonitorRecord>) =>
		(!separateNameColumn && row.original.name) || row.getValue<string>("target")
	const compareTargets = (a: Row<NetworkMonitorRecord>, b: Row<NetworkMonitorRecord>) =>
		targetSortValue(a).localeCompare(targetSortValue(b), undefined, { numeric: true })

	return [
		{
			id: "select",
			header: ({ table }) => (
				<Checkbox
					className="ms-2"
					checked={table.getIsAllRowsSelected() || (table.getIsSomeRowsSelected() && "indeterminate")}
					onClick={(event) => event.stopPropagation()}
					onCheckedChange={(value) => table.toggleAllRowsSelected(!!value)}
					aria-label={t`Select all`}
				/>
			),
			cell: ({ row }) => (
				<Checkbox
					checked={row.getIsSelected()}
					onClick={(event) => event.stopPropagation()}
					onCheckedChange={(value) => row.toggleSelected(!!value)}
					aria-label={t`Select row`}
				/>
			),
			enableSorting: false,
			enableHiding: false,
			size: 44,
		},
		{
			id: "system",
			meta: { label: t`System` },
			accessorFn: (record) => record.system,
			sortingFn: (a, b) => {
				const allSystems = $allSystemsById.get()
				const systemNameA = allSystems[a.original.system]?.name ?? ""
				const systemNameB = allSystems[b.original.system]?.name ?? ""
				const primary = systemNameA.localeCompare(systemNameB)
				if (primary !== 0) {
					return primary
				}
				return compareTargets(a, b)
			},
			header: ({ column }) => <HeaderButton column={column} name={t`System`} Icon={ServerIcon} />,
			cell: ({ getValue }) => {
				const system = useStore($allSystemsById)[getValue() as string] as SystemRecord | undefined
				const name = system?.name
				const status = system?.status as SystemStatus // undefined val is fine but makes lsp mad

				return useMemo(
					() => (
						<div className="ms-1.5 max-w-44 flex gap-2 items-center tabular-nums">
							<span className={cn("shrink-0 size-2 rounded-full", SYSTEM_STATUS_COLORS[status])} />
							<span className="truncate">{name}</span>
						</div>
					),
					[status, name]
				)
			},
		},
		{
			id: "name",
			meta: { label: t`Name` },
			accessorFn: (record) => record.name ?? "",
			sortingFn: (a, b) =>
				(a.getValue("name") as string).localeCompare(b.getValue("name") as string, undefined, { numeric: true }),
			header: ({ column }) => <HeaderButton column={column} name={t`Name`} Icon={TagIcon} />,
			cell: ({ getValue }) => {
				const name = getValue() as string
				if (!name) {
					return <span className="ms-1.5 text-muted-foreground">-</span>
				}
				return (
					<span className="ms-1.5 block max-w-44 truncate" title={name}>
						{name}
					</span>
				)
			},
		},
		{
			id: "target",
			meta: { label: t`Target` },
			sortingFn: compareTargets,
			// The protocol column shows the IP version as a badge, so leave it out of the target.
			accessorFn: (record) => getMonitorTarget({ ...record, ipVersion: 0 }),
			header: ({ column }) => <HeaderButton column={column} name={t`Target`} Icon={GlobeIcon} />,
			cell: ({ row, getValue }) => {
				const monitor = row.original
				const name = separateNameColumn ? "" : monitor.name
				const target = getValue() as string
				const { status } = useStore($allSystemsById)[monitor.system] || {}

				let color = "bg-green-500"
				if (!monitor.enabled || status === SystemStatus.Paused) {
					color = "bg-primary/40"
				} else if (status === SystemStatus.Down || status === SystemStatus.Pending) {
					color = "bg-yellow-500"
				} else if (monitor.updated && !monitor.res) {
					color = "bg-red-500"
				}
				return (
					<div className="ms-1.5 max-w-64 flex gap-2 items-center tabular-nums">
						<span className={cn("shrink-0 size-2 rounded-full", color)} />
						<div className="min-w-0">
							<div className="truncate" title={name || monitor.target}>
								{name || target}
							</div>
							{name && (
								<div className="truncate text-xs text-muted-foreground" title={monitor.target}>
									{target}
								</div>
							)}
						</div>
					</div>
				)
			},
		},
		{
			id: "protocol",
			meta: { label: t`Protocol` },
			accessorFn: (record) => getMonitorProtocolLabel(record),
			header: ({ column }) => <HeaderButton column={column} name={t`Protocol`} Icon={ArrowLeftRightIcon} />,
			cell: ({ row, getValue }) => {
				const protocol = getValue() as string
				if (row.original.skipTlsVerify) {
					return (
						<Badge className={cn("uppercase gap-1", protocolColors.insecure)}>
							{protocol}
							<ShieldOffIcon className="size-3" />
						</Badge>
					)
				}
				return <Badge className={cn("uppercase", protocolColors[protocol])}>{protocol}</Badge>
			},
		},
		{
			id: "ipVersion",
			meta: { label: t`IP Version` },
			accessorFn: (record) => record.ipVersion ?? 0,
			header: ({ column }) => <HeaderButton column={column} name={t`IP`} Icon={Layers2Icon} />,
			cell: ({ getValue }) => {
				const ipVersion = getValue() as number
				return <Badge variant="secondary">{ipVersion ? `IPv${ipVersion}` : <Trans>Auto</Trans>}</Badge>
			},
		},
		{
			id: "interval",
			meta: { label: t`Interval` },
			accessorFn: (record) => record.interval,
			invertSorting: true,
			header: ({ column }) => <HeaderButton column={column} name={t`Interval`} Icon={RefreshCwIcon} />,
			cell: ({ getValue }) => <span className="ms-1.5 tabular-nums">{getValue() as number}s</span>,
		},
		{
			id: "res",
			meta: { label: t`Response` },
			accessorFn: (record) => record.res,
			invertSorting: true,
			header: ({ column }) => <HeaderButton column={column} name={t`Response`} Icon={TimerIcon} />,
			cell: responseTimeCell,
		},
		{
			id: "res1h",
			meta: { label: t`Avg 1h` },
			accessorFn: (record) => record.resAvg1h,
			invertSorting: true,
			header: ({ column }) => <HeaderButton column={column} name={t`Avg 1h`} Icon={TimerIcon} />,
			cell: responseTimeCell,
		},
		{
			id: "max1h",
			meta: { label: t`Max 1h` },
			accessorFn: (record) => record.resMax1h,
			invertSorting: true,
			header: ({ column }) => <HeaderButton column={column} name={t`Max 1h`} Icon={TimerIcon} />,
			cell: responseTimeCell,
		},
		{
			id: "min1h",
			meta: { label: t`Min 1h` },
			accessorFn: (record) => record.resMin1h,
			invertSorting: true,
			header: ({ column }) => <HeaderButton column={column} name={t`Min 1h`} Icon={TimerIcon} />,
			cell: responseTimeCell,
		},
		{
			id: "loss",
			meta: { label: t`Loss 1h` },
			accessorFn: (record) => record.loss1h,
			invertSorting: true,
			header: ({ column }) => <HeaderButton column={column} name={t`Loss 1h`} Icon={WifiOffIcon} />,
			cell: ({ row }) => {
				const { loss1h, res, system } = row.original
				const systemRecord = useStore($allSystemsById)[system]

				if (loss1h === undefined || (!res && !loss1h)) {
					return <span className="ms-1.5 text-muted-foreground">-</span>
				}

				const muted = isMuted(row.original, systemRecord)
				let color = "bg-green-500"
				if (muted) {
					color = "bg-muted-foreground/50"
				} else if (loss1h) {
					color = loss1h > 20 ? "bg-red-500" : "bg-yellow-500"
				}
				return (
					<span className="ms-1.5 tabular-nums flex gap-2 items-center">
						<span className={cn("shrink-0 size-2 rounded-full", color)} />
						{loss1h === 100 ? loss1h : decimalString(loss1h, loss1h >= 10 ? 1 : 2)}%
					</span>
				)
			},
		},
		{
			id: "cert",
			meta: { label: t`Certificate` },
			accessorFn: (record) => record.certInfo?.expires,
			header: ({ column }) => <HeaderButton column={column} name={t`Certificate`} Icon={ShieldCheckIcon} />,
			cell: ({ row }) => {
				const { certInfo, system } = row.original
				const systemRecord = useStore($allSystemsById)[system]

				if (!certInfo?.expires) {
					return <span className="ms-1.5 text-muted-foreground">-</span>
				}

				const daysLeft = getCertDaysLeft(certInfo)
				const color = isMuted(row.original, systemRecord)
					? "bg-muted-foreground/50"
					: certExpiryDotColors[getCertExpiryLevel(daysLeft)]
				return (
					<span className="ms-1.5 tabular-nums flex gap-2 items-center">
						<span className={cn("shrink-0 size-2 rounded-full", color)} />
						{daysLeft < 0 ? <Trans>Expired</Trans> : <Plural value={daysLeft} one="# day" other="# days" />}
					</span>
				)
			},
		},
		{
			id: "updated",
			meta: { label: t`Updated` },
			invertSorting: true,
			accessorFn: (record) => record.updated,
			header: ({ column }) => <HeaderButton column={column} name={t`Updated`} Icon={ClockIcon} />,
			cell: ({ getValue }) => {
				const timestamp = getValue() as number
				if (!timestamp) {
					return <span className="ms-1.5 text-muted-foreground">-</span>
				}
				return <span className="ms-1.5 tabular-nums">{hourWithSeconds(timestamp)}</span>
			},
		},
		{
			id: "actions",
			enableSorting: false,
			enableHiding: false,
			header: () => null,
			size: 40,
			cell: ({ row, table }) => {
				const selectedRows = table.getSelectedRowModel().rows
				const actionRows =
					row.getIsSelected() && selectedRows.length > 1
						? selectedRows.map((selectedRow) => selectedRow.original)
						: [row.original]
				const isBulkAction = actionRows.length > 1
				const shouldPause = actionRows.some((monitor) => monitor.enabled)
				const bulkCopyContent = actionRows.map((monitor) => formatBulkMonitorLine(monitor)).join("\n")
				return (
					<DropdownMenu>
						<DropdownMenuTrigger asChild>
							<Button variant="ghost" size="icon" className="size-10">
								<span className="sr-only">
									<Trans>Open menu</Trans>
								</span>
								<MoreHorizontalIcon className="w-5" />
							</Button>
						</DropdownMenuTrigger>
						<DropdownMenuContent align="end" onClick={(event) => event.stopPropagation()}>
							{!isBulkAction && (
								<DropdownMenuItem
									onClick={() => {
										onEdit?.(row.original)
									}}
								>
									<PenBoxIcon className="me-2.5 size-4" />
									<Trans>Edit</Trans>
								</DropdownMenuItem>
							)}
							<DropdownMenuItem
								onClick={() => {
									onSetEnabled?.(actionRows, !shouldPause)
								}}
							>
								{shouldPause ? (
									<>
										<PauseCircleIcon className="me-2.5 size-4" />
										<Trans>Pause</Trans>
									</>
								) : (
									<>
										<PlayCircleIcon className="me-2.5 size-4" />
										<Trans>Resume</Trans>
									</>
								)}
							</DropdownMenuItem>
							<DropdownMenuItem
								onClick={() => {
									copyToClipboard(bulkCopyContent)
								}}
							>
								<CopyIcon className="me-2.5 size-4" />
								<Trans>Copy bulk config</Trans>
							</DropdownMenuItem>
							<DropdownMenuSeparator />
							<DropdownMenuItem
								onClick={() => {
									onDelete?.(actionRows)
								}}
							>
								<Trash2Icon className="me-2.5 size-4" />
								<Trans>Delete</Trans>
							</DropdownMenuItem>
						</DropdownMenuContent>
					</DropdownMenu>
				)
			},
		},
	]
}

const responseTimeThresholds = {
	http: { warning: 800_000, critical: 3_000_000 },
	tcp: { warning: 500_000, critical: 2_000_000 },
	icmp: { warning: 100_000, critical: 500_000 },
	dns: { warning: 150_000, critical: 800_000 },
}

function responseTimeCell(cell: CellContext<NetworkMonitorRecord, unknown>) {
	const monitor = cell.row.original
	const systemRecord = useStore($allSystemsById)[monitor.system]
	const responseTime = cell.getValue() as number | undefined

	if (!responseTime) {
		return <span className="ms-1.5 text-muted-foreground">-</span>
	}

	const muted = isMuted(monitor, systemRecord)
	let color = "bg-green-500"
	if (muted) {
		color = "bg-muted-foreground/50"
	} else if (responseTime > responseTimeThresholds[monitor.protocol].warning) {
		color = "bg-yellow-500"
	}
	if (!muted && responseTime > responseTimeThresholds[monitor.protocol].critical) {
		color = "bg-red-500"
	}
	return (
		<span className="ms-1.5 tabular-nums flex gap-2 items-center">
			<span className={cn("shrink-0 size-2 rounded-full", color)} />
			{formatMicroseconds(responseTime)}
		</span>
	)
}

function HeaderButton({
	column,
	name,
	Icon,
}: {
	column: Column<NetworkMonitorRecord>
	name: string
	Icon: React.ElementType
}) {
	const isSorted = column.getIsSorted()
	return (
		<Button
			className={cn(
				"h-9 px-3 flex items-center gap-2 duration-50",
				isSorted && "bg-accent/70 light:bg-accent text-accent-foreground/90"
			)}
			variant="ghost"
			onClick={() => column.toggleSorting(column.getIsSorted() === "asc")}
		>
			{Icon && <Icon className="size-4" />}
			{name}
		</Button>
	)
}
