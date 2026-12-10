import { t } from "@lingui/core/macro"
import { useStore } from "@nanostores/react"
import type { Column, ColumnDef } from "@tanstack/react-table"
import {
	ActivityIcon,
	ArrowDownUpIcon,
	BoxesIcon,
	ClockIcon,
	CpuIcon,
	HardDriveIcon,
	MemoryStickIcon,
	ServerIcon,
	TagIcon,
	TimerIcon,
} from "lucide-react"
import { Button } from "@/components/ui/button"
import { $allSystemsById } from "@/lib/stores"
import { cn, decimalString, formatBytes, hourWithSeconds, secondsToUptimeString } from "@/lib/utils"
import type { PveGuestRecord } from "@/types"
import { Badge } from "../ui/badge"
import { EthernetIcon, ProxmoxIcon } from "../ui/icons"

/** Sort order for guest statuses: running first, unknown states last */
const statusOrder: Record<string, number> = { running: 0, paused: 1, suspended: 2, stopped: 3 }

export function guestStatusLabel(status: string): string {
	switch (status) {
		case "running":
			return t`Running`
		case "stopped":
			return t`Stopped`
		case "paused":
			return t`Paused`
		case "suspended":
			return t`Suspended`
		default:
			return status || t`Unknown`
	}
}

export function guestTypeLabel(type: string): string {
	return type === "lxc" ? "LXC" : "VM"
}

export function GuestStatusBadge({ status }: { status: string }) {
	return (
		<Badge variant="outline" className="dark:border-white/12">
			<span
				className={cn("size-2 me-1.5 rounded-full", {
					"bg-green-500": status === "running",
					"bg-zinc-500": status === "stopped",
					"bg-yellow-500": status === "paused" || status === "suspended",
					"bg-red-500": !(status in statusOrder),
				})}
			></span>
			{guestStatusLabel(status)}
		</Badge>
	)
}

/** Formats bytes (or bytes per second) with one decimal at 10 and above */
export function formatGuestBytes(bytes: number, perSecond = false) {
	const { value, unit } = formatBytes(bytes, perSecond)
	return `${decimalString(value, value >= 10 ? 1 : 2)} ${unit}`
}

const notAvailable = <span className="ms-1.5 text-muted-foreground">-</span>

export const proxmoxGuestCols: ColumnDef<PveGuestRecord>[] = [
	{
		id: "system",
		accessorFn: (record) => record.system,
		sortingFn: (a, b) => {
			const allSystems = $allSystemsById.get()
			const systemNameA = allSystems[a.original.system]?.name ?? ""
			const systemNameB = allSystems[b.original.system]?.name ?? ""
			return systemNameA.localeCompare(systemNameB) || a.original.vmid - b.original.vmid
		},
		header: ({ column }) => <HeaderButton column={column} name={t`System`} Icon={ServerIcon} />,
		cell: ({ getValue }) => {
			const allSystems = useStore($allSystemsById)
			return <div className="ms-1.5 max-w-40 truncate">{allSystems[getValue() as string]?.name ?? ""}</div>
		},
	},
	{
		id: "name",
		sortingFn: (a, b) => a.original.name.localeCompare(b.original.name) || a.original.vmid - b.original.vmid,
		accessorFn: (record) => record.name,
		header: ({ column }) => <HeaderButton column={column} name={t`Name`} Icon={ProxmoxIcon} />,
		cell: ({ row }) => (
			<div className="ms-1.5 xl:max-w-48 flex items-baseline gap-1.5 min-w-0">
				<span className="truncate">{row.original.name}</span>
				<span className="text-xs text-muted-foreground tabular-nums">{row.original.vmid}</span>
			</div>
		),
	},
	{
		id: "type",
		accessorFn: (record) => record.type,
		header: ({ column }) => <HeaderButton column={column} name={t`Type`} Icon={BoxesIcon} />,
		cell: ({ getValue }) => (
			<Badge variant="outline" className="ms-1 dark:border-white/12">
				{guestTypeLabel(getValue() as string)}
			</Badge>
		),
	},
	{
		id: "status",
		accessorFn: (record) => record.status,
		sortingFn: (a, b) => (statusOrder[a.original.status] ?? 9) - (statusOrder[b.original.status] ?? 9),
		header: ({ column }) => <HeaderButton column={column} name={t`Status`} Icon={ActivityIcon} />,
		cell: ({ getValue }) => <GuestStatusBadge status={getValue() as string} />,
	},
	{
		id: "cpu",
		accessorFn: (record) => record.cpu,
		invertSorting: true,
		header: ({ column }) => <HeaderButton column={column} name={t`CPU`} Icon={CpuIcon} />,
		cell: ({ getValue, row }) => {
			if (row.original.status !== "running") return notAvailable
			const val = getValue() as number
			return <span className="ms-1 tabular-nums">{`${decimalString(val, val >= 10 ? 1 : 2)}%`}</span>
		},
	},
	{
		id: "memory",
		accessorFn: (record) => record.mem,
		invertSorting: true,
		header: ({ column }) => <HeaderButton column={column} name={t`Memory`} Icon={MemoryStickIcon} />,
		cell: ({ row }) => {
			const { mem, maxmem, status } = row.original
			return (
				<span className="ms-1 tabular-nums">
					{status === "running" && formatGuestBytes(mem)}
					{maxmem > 0 && (
						<span className="text-muted-foreground">
							{status === "running" ? " / " : ""}
							{formatGuestBytes(maxmem)}
						</span>
					)}
				</span>
			)
		},
	},
	{
		id: "disk",
		// qemu does not report disk usage, so sort by allocated size
		accessorFn: (record) => record.disk || record.maxdisk,
		invertSorting: true,
		header: ({ column }) => <HeaderButton column={column} name={t`Disk`} Icon={HardDriveIcon} />,
		cell: ({ row }) => {
			const { disk, maxdisk } = row.original
			if (!disk && !maxdisk) return notAvailable
			return (
				<span className="ms-1 tabular-nums">
					{disk > 0 && formatGuestBytes(disk)}
					{maxdisk > 0 && (
						<span className="text-muted-foreground">
							{disk > 0 ? " / " : ""}
							{formatGuestBytes(maxdisk)}
						</span>
					)}
				</span>
			)
		},
	},
	{
		id: "net",
		accessorFn: (record) => record.netSent + record.netRecv,
		invertSorting: true,
		header: ({ column }) => <HeaderButton column={column} name={t`Net`} Icon={EthernetIcon} />,
		minSize: 112,
		cell: ({ getValue, row }) => {
			if (row.original.status !== "running") return notAvailable
			return <div className="ms-1 tabular-nums">{formatGuestBytes(getValue() as number, true)}</div>
		},
	},
	{
		id: "diskio",
		accessorFn: (record) => record.diskRead + record.diskWrite,
		invertSorting: true,
		header: ({ column }) => <HeaderButton column={column} name={t`Disk I/O`} Icon={ArrowDownUpIcon} />,
		minSize: 112,
		cell: ({ getValue, row }) => {
			if (row.original.status !== "running") return notAvailable
			return <div className="ms-1 tabular-nums">{formatGuestBytes(getValue() as number, true)}</div>
		},
	},
	{
		id: "uptime",
		accessorFn: (record) => record.uptime,
		invertSorting: true,
		header: ({ column }) => <HeaderButton column={column} name={t`Uptime`} Icon={TimerIcon} />,
		cell: ({ getValue, row }) => {
			const uptime = getValue() as number
			if (row.original.status !== "running" || !uptime) return notAvailable
			return <span className="ms-1 tabular-nums">{secondsToUptimeString(uptime)}</span>
		},
	},
	{
		id: "tags",
		accessorFn: (record) => record.tags || undefined,
		header: ({ column }) => <HeaderButton column={column} name={t`Tags`} Icon={TagIcon} />,
		cell: ({ getValue }) => {
			const tags = (getValue() as string | undefined)?.split(/[;,\s]+/).filter(Boolean)
			if (!tags?.length) return notAvailable
			return (
				<div className="ms-1 flex gap-1 max-w-48 overflow-hidden">
					{tags.map((tag) => (
						<Badge key={tag} variant="secondary" className="font-normal">
							{tag}
						</Badge>
					))}
				</div>
			)
		},
	},
	{
		id: "updated",
		invertSorting: true,
		accessorFn: (record) => record.updated,
		header: ({ column }) => <HeaderButton column={column} name={t`Updated`} Icon={ClockIcon} />,
		cell: ({ getValue }) => {
			const timestamp = getValue() as number
			return <span className="ms-1 tabular-nums">{hourWithSeconds(new Date(timestamp).toISOString())}</span>
		},
	},
]

function HeaderButton({
	column,
	name,
	Icon,
}: {
	column: Column<PveGuestRecord>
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
