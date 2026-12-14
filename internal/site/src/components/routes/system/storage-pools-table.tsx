import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Card, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { DataTablePagination, usePagination } from "@/components/ui/data-table-pagination"
import {
	sortableHeader,
	TableFilterInput,
	TableSettingsMenu,
	useTableSettings,
} from "@/components/ui/data-table-settings"
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "@/components/ui/dropdown-menu"
import { Input } from "@/components/ui/input"
import { Separator } from "@/components/ui/separator"
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from "@/components/ui/sheet"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { isReadOnlyUser, pb } from "@/lib/api"
import { cn, formatBytes, formatShortDate, hourWithSeconds, matchesTableFilter, toFixedFloat } from "@/lib/utils"
import type { ZfsDataset, ZfsPoolRecord, ZfsVdev } from "@/types"
import { plural, t } from "@lingui/core/macro"
import { Trans } from "@lingui/react/macro"
import { applyRaidDevices, getRaidStatus, type RaidDevice, type RaidHealth, type RaidStatus } from "./raid-status"
import type { ColumnDef } from "@tanstack/react-table"
import {
	flexRender,
	getCoreRowModel,
	getFilteredRowModel,
	getPaginationRowModel,
	getSortedRowModel,
	useReactTable,
} from "@tanstack/react-table"
import {
	ActivityIcon,
	BinaryIcon,
	CheckCircleIcon,
	CircleAlertIcon,
	ClockIcon,
	DatabaseIcon,
	HardDriveDownloadIcon,
	HardDriveIcon,
	HardDriveUploadIcon,
	LoaderCircleIcon,
	MoreHorizontalIcon,
	RefreshCwIcon,
	RotateCwIcon,
	XCircleIcon,
	XIcon,
	FolderTreeIcon,
} from "lucide-react"
import { useCallback, useEffect, useMemo, useRef, useState } from "react"

import { RawCapacityLabel } from "./raw-capacity-label"

function raidHealthLabel(health: RaidHealth) {
	switch (health) {
		case "ok":
			return t`OK`
		case "warning":
			return t`Warning`
		case "failed":
			return t`Failed`
		default:
			return t`Unknown`
	}
}

function raidSyncLabel(status: RaidStatus) {
	const label = status.sync === "checking" ? t`Checking` : status.sync === "repairing" ? t`Repairing` : t`Rebuilding`
	return status.progress === undefined ? label : `${label} · ${status.progress}%`
}

const ZFS_POOL_FIELDS = "id,system,name,display_name,health,size,alloc,free,raw,scrub,vdevs,details_updated,updated"

/** Reports whether any vdev has nonzero read, write, or checksum errors. */
function hasVdevErrors(vdevs?: ZfsVdev[] | null): boolean {
	return !!vdevs?.some((vdev) => vdev.readErrs || vdev.writeErrs || vdev.checksumErrs)
}

/** Maps a zpool health string to a Badge variant. An ONLINE pool with vdev
 * error counters (e.g. corrected checksum errors) is shown as a warning. */
function healthVariant(health: string, hasErrors = false): "success" | "warning" | "danger" | "outline" {
	switch (health) {
		case "ONLINE":
			return hasErrors ? "warning" : "success"
		case "DEGRADED":
			return "warning"
		case "FAULTED":
		case "OFFLINE":
		case "UNAVAIL":
		case "REMOVED":
		case "SUSPENDED":
			return "danger"
		default:
			return "outline"
	}
}

function formatCapacity(bytes: number): string {
	if (!bytes) return "-"
	const { value, unit } = formatBytes(bytes)
	return `${toFixedFloat(value, value >= 10 ? 1 : 2)} ${unit}`
}

type StoragePoolRow = ZfsPoolRecord & {
	kind: "pool" | "raid"
	raidStatus?: RaidStatus
}

const healthRank = { success: 0, warning: 1, danger: 2, outline: 3 } as const

/** Severity of a row's health badge, so ZFS and RAID rows sort on one scale. */
function healthSeverity(row: StoragePoolRow): number {
	const variant =
		row.kind === "raid" ? (row.raidStatus?.variant ?? "outline") : healthVariant(row.health, hasVdevErrors(row.vdevs))
	return healthRank[variant]
}

/** Formats a capacity cell; RAID rows have no used/free figures and may lack a size. */
function capacityCell(bytes: number | undefined, raw?: boolean) {
	if (bytes === undefined) return <span className="ms-1.5 text-muted-foreground">-</span>
	return (
		<span className="ms-1.5 tabular-nums">
			{formatCapacity(bytes)}
			{raw ? ` (${t`Raw`})` : ""}
		</span>
	)
}

function poolType(pool: StoragePoolRow): string {
	if (pool.kind === "raid") return "RAID"
	return pool.name.startsWith("b:") ? "Btrfs" : "ZFS"
}

function asPoolRow(pool: ZfsPoolRecord): StoragePoolRow {
	return { ...pool, kind: "pool" }
}

function asRaidRow(device: RaidDevice): StoragePoolRow {
	const status = getRaidStatus(device)
	return {
		id: device.id,
		system: device.system,
		name: device.name,
		display_name: device.name,
		health: status.health,
		size: device.capacity ?? 0,
		alloc: 0,
		free: 0,
		scrub: null,
		vdevs: null,
		datasets: null,
		details_updated: device.updated ?? "",
		updated: device.updated ?? "",
		kind: "raid",
		raidStatus: status,
	} as StoragePoolRow
}

const columns: ColumnDef<StoragePoolRow>[] = [
	{
		id: "name",
		meta: { label: () => `Pool`, Icon: DatabaseIcon },
		enableHiding: false,
		accessorFn: (pool) => pool.display_name || pool.name,
		header: sortableHeader,
		cell: ({ getValue, row }) => {
			const status = row.original.raidStatus
			const members =
				status?.members === undefined ? undefined : plural(status.members, { one: "# disk", other: "# disks" })
			const detail = row.original.kind === "raid" ? [status?.level, members].filter(Boolean).join(" · ") : ""
			return (
				<span className="ms-1.5">
					<span className="font-medium">{getValue() as string}</span>
					{detail && <span className="block text-xs text-muted-foreground">{detail}</span>}
				</span>
			)
		},
	},
	{
		id: "type",
		meta: { label: () => t`Type`, Icon: FolderTreeIcon },
		accessorFn: poolType,
		header: sortableHeader,
		cell: ({ getValue }) => {
			const type = getValue() as string
			const typeClass =
				type === "ZFS"
					? "bg-blue-200 text-blue-800"
					: type === "RAID"
						? "bg-purple-200 text-purple-800"
						: "bg-yellow-200 text-yellow-800"
			return (
				<Badge variant="outline" className={cn("border-transparent", typeClass)}>
					{type}
				</Badge>
			)
		},
	},
	{
		accessorKey: "health",
		meta: { label: () => t`Health`, Icon: ActivityIcon },
		sortingFn: (a, b) => healthSeverity(a.original) - healthSeverity(b.original),
		header: sortableHeader,
		cell: ({ getValue, row }) => {
			const status = row.original.raidStatus
			if (row.original.kind === "raid" && status) {
				return <Badge variant={status.variant}>{raidHealthLabel(status.health)}</Badge>
			}
			const health = (getValue() as string) || ""
			return <Badge variant={healthVariant(health, hasVdevErrors(row.original.vdevs))}>{health || t`Unknown`}</Badge>
		},
	},
	{
		id: "size",
		meta: { label: () => t`Capacity`, Icon: BinaryIcon },
		accessorFn: (record) => (record.kind === "raid" && !record.size ? undefined : record.size),
		invertSorting: true,
		sortUndefined: "last",
		header: sortableHeader,
		cell: ({ getValue, row }) => capacityCell(getValue() as number | undefined, row.original.raw),
	},
	{
		id: "used",
		meta: { label: () => t`Used`, Icon: HardDriveDownloadIcon },
		accessorFn: (record) => (record.kind === "raid" ? undefined : record.alloc),
		invertSorting: true,
		sortUndefined: "last",
		header: sortableHeader,
		cell: ({ getValue, row }) => capacityCell(getValue() as number | undefined, row.original.raw),
	},
	{
		id: "free",
		meta: { label: () => t({ message: `Free`, context: "Free space" }), Icon: HardDriveUploadIcon },
		accessorFn: (record) => (record.kind === "raid" ? undefined : record.free),
		invertSorting: true,
		sortUndefined: "last",
		header: sortableHeader,
		cell: ({ getValue, row }) => capacityCell(row.original.raw ? undefined : (getValue() as number | undefined)),
	},
	{
		id: "scrub",
		meta: { label: () => `Scrub`, Icon: RotateCwIcon },
		accessorFn: (record) => (record.kind === "raid" ? (record.raidStatus?.sync ?? "") : (record.scrub?.state ?? "")),
		header: sortableHeader,
		cell: ({ row }) => {
			const status = row.original.raidStatus
			if (row.original.kind === "raid") {
				if (!status?.sync) return <span className="ms-1.5 text-muted-foreground">{t`None`}</span>
				return <span className="ms-1.5 tabular-nums">{raidSyncLabel(status)}</span>
			}
			const scrub = row.original.scrub
			if (!scrub?.state) return <span className="ms-1.5 text-muted-foreground">{t`None`}</span>
			return (
				<span className="ms-1.5 tabular-nums">
					{scrub.state}
					{scrub.progress ? ` (${scrub.progress})` : ""}
				</span>
			)
		},
	},
	{
		id: "updated",
		meta: { label: () => t`Updated`, Icon: ClockIcon },
		invertSorting: true,
		accessorFn: (record) => record.details_updated || record.updated,
		header: sortableHeader,
		cell: ({ getValue }) => {
			const timestamp = getValue() as string
			if (!timestamp) return null
			const formatter =
				new Date(timestamp).toDateString() === new Date().toDateString() ? hourWithSeconds : formatShortDate
			return <span className="ms-1 tabular-nums">{formatter(timestamp)}</span>
		},
	},
]

function VdevTable({ vdevs }: { vdevs: ZfsVdev[] }) {
	if (!vdevs?.length) return null
	return (
		<div className="overflow-x-auto rounded-md border">
			<Table>
				<TableHeader>
					<TableRow>
						<TableHead>Vdev</TableHead>
						<TableHead>{t`State`}</TableHead>
						<TableHead className="text-right">{t`Read errors`}</TableHead>
						<TableHead className="text-right">{t`Write errors`}</TableHead>
						<TableHead className="text-right">{t`Checksum errors`}</TableHead>
					</TableRow>
				</TableHeader>
				<TableBody>
					{vdevs.map((vdev) => (
						<TableRow key={vdev.name}>
							<TableCell className="font-mono text-xs">{vdev.name}</TableCell>
							<TableCell>
								<Badge variant={healthVariant(vdev.state ?? "")} className="font-normal">
									{vdev.state ?? "-"}
								</Badge>
							</TableCell>
							<TableCell
								className={cn("text-right tabular-nums", (vdev.readErrs ?? 0) > 0 && "text-red-600 dark:text-red-400")}
							>
								{vdev.readErrs ?? 0}
							</TableCell>
							<TableCell
								className={cn("text-right tabular-nums", (vdev.writeErrs ?? 0) > 0 && "text-red-600 dark:text-red-400")}
							>
								{vdev.writeErrs ?? 0}
							</TableCell>
							<TableCell
								className={cn(
									"text-right tabular-nums",
									(vdev.checksumErrs ?? 0) > 0 && "text-red-600 dark:text-red-400"
								)}
							>
								{vdev.checksumErrs ?? 0}
							</TableCell>
						</TableRow>
					))}
				</TableBody>
			</Table>
		</div>
	)
}

const datasetColumns: ColumnDef<ZfsDataset>[] = [
	{
		accessorKey: "name",
		meta: { label: () => `Dataset`, Icon: DatabaseIcon },
		sortingFn: (a, b) => a.original.name.localeCompare(b.original.name),
		header: sortableHeader,
		cell: ({ getValue }) => <span className="font-mono text-xs">{getValue() as string}</span>,
	},
	{
		id: "used",
		meta: { label: () => t`Used`, Icon: HardDriveDownloadIcon },
		accessorFn: (ds) => ds.used ?? 0,
		invertSorting: true,
		header: sortableHeader,
		cell: ({ getValue }) => <span className="text-right tabular-nums">{formatCapacity(getValue() as number)}</span>,
	},
	{
		id: "avail",
		meta: { label: () => t({ message: `Available`, context: "Disk space available" }), Icon: HardDriveUploadIcon },
		accessorFn: (ds) => ds.avail ?? 0,
		invertSorting: true,
		header: sortableHeader,
		cell: ({ getValue }) => <span className="text-right tabular-nums">{formatCapacity(getValue() as number)}</span>,
	},
	{
		accessorKey: "mount",
		meta: { label: () => t`Mountpoint`, Icon: HardDriveIcon },
		sortingFn: (a, b) => (a.original.mount ?? "").localeCompare(b.original.mount ?? ""),
		header: sortableHeader,
		cell: ({ getValue }) => (
			<span className="font-mono text-xs text-muted-foreground">{(getValue() as string) || "-"}</span>
		),
	},
]

function DatasetTable({ datasets }: { datasets: ZfsDataset[] }) {
	const [filter, setFilter] = useState("")
	const filtered = useMemo(() => {
		if (!datasets) return []
		if (!filter) return datasets
		const needle = filter.toLowerCase()
		return datasets.filter((ds) => ds.name.toLowerCase().includes(needle))
	}, [datasets, filter])

	const table = useReactTable({
		data: filtered,
		columns: datasetColumns,
		getCoreRowModel: getCoreRowModel(),
		getSortedRowModel: getSortedRowModel(),
	})

	if (!datasets?.length) return null
	return (
		<div>
			<div className="mb-2 flex items-center justify-between gap-4">
				<h3 className="text-base font-semibold">Datasets</h3>
				<div className="relative w-64 max-w-full">
					<Input
						placeholder={t`Filter...`}
						value={filter}
						onChange={(e) => setFilter(e.target.value)}
						className="px-4 w-full"
					/>
					{filter && (
						<Button
							type="button"
							variant="ghost"
							size="icon"
							aria-label={t`Clear`}
							className="absolute right-1 top-1/2 -translate-y-1/2 h-7 w-7 text-muted-foreground"
							onClick={() => setFilter("")}
						>
							<XIcon className="h-4 w-4" />
						</Button>
					)}
				</div>
			</div>
			<div className="max-h-80 overflow-auto rounded-md border">
				<Table>
					<TableHeader className="sticky top-0 z-10">
						{table.getHeaderGroups().map((headerGroup) => (
							<TableRow key={headerGroup.id}>
								{headerGroup.headers.map((header) => (
									<TableHead key={header.id} className="px-2">
										{header.isPlaceholder ? null : flexRender(header.column.columnDef.header, header.getContext())}
									</TableHead>
								))}
							</TableRow>
						))}
					</TableHeader>
					<TableBody>
						{table.getRowModel().rows.map((row) => (
							<TableRow key={row.id}>
								{row.getVisibleCells().map((cell) => (
									<TableCell key={cell.id} className="ps-5 whitespace-pre">
										{flexRender(cell.column.columnDef.cell, cell.getContext())}
									</TableCell>
								))}
							</TableRow>
						))}
					</TableBody>
				</Table>
			</div>
		</div>
	)
}

function PoolSheet({
	poolId,
	open,
	onOpenChange,
}: {
	poolId: string | null
	open: boolean
	onOpenChange: (open: boolean) => void
}) {
	const [pool, setPool] = useState<ZfsPoolRecord | null>(null)
	const titleRef = useRef<HTMLHeadingElement>(null)
	const [isLoading, setIsLoading] = useState(false)

	useEffect(() => {
		let active = true
		if (!poolId) {
			setPool(null)
			return
		}
		// Only fetch when opening, not when closing (keeps data visible during close animation)
		if (!open) return
		setIsLoading(true)
		pb.collection("zfs_pools")
			.getOne(poolId)
			.then((record) => active && setPool(record as ZfsPoolRecord))
			.catch(() => active && setPool(null))
			.finally(() => active && setIsLoading(false))
		return () => {
			active = false
		}
	}, [open, poolId])

	const health = pool?.health || ""
	const healthVariantValue = healthVariant(health, hasVdevErrors(pool?.vdevs))
	const HealthIcon =
		healthVariantValue === "success"
			? CheckCircleIcon
			: healthVariantValue === "warning"
				? CircleAlertIcon
				: XCircleIcon

	return (
		<Sheet open={open} onOpenChange={onOpenChange}>
			<SheetContent
				className="w-full sm:max-w-220 gap-0 overflow-y-auto"
				onOpenAutoFocus={(event) => {
					event.preventDefault()
					titleRef.current?.focus()
				}}
			>
				<SheetHeader className="mb-0 border-b">
					<SheetTitle ref={titleRef} tabIndex={-1} className="flex items-center gap-2 outline-none">
						{pool ? pool.display_name || pool.name : `Storage Pool`}
						{pool && <Badge variant={healthVariantValue}>{health}</Badge>}
					</SheetTitle>
					<SheetDescription className="flex flex-wrap items-center gap-x-2 gap-y-1">
						{pool?.size ? formatCapacity(pool.size) : null}
						{pool?.raw && <RawCapacityLabel />}
						{pool?.alloc ? (
							<>
								<Separator orientation="vertical" className="h-2.5 bg-muted-foreground opacity-70" />
								<span>
									<Trans>Used</Trans>: {formatCapacity(pool.alloc)}
									{pool.raw ? ` (${t`Raw`})` : ""}
								</span>
							</>
						) : null}
						{pool?.free && !pool.raw ? (
							<>
								<Separator orientation="vertical" className="h-2.5 bg-muted-foreground opacity-70" />
								<span>
									<Trans context="Free space">Free</Trans>: {formatCapacity(pool.free)}
								</span>
							</>
						) : null}
					</SheetDescription>
				</SheetHeader>
				<div className="flex-1 p-4 flex flex-col gap-4">
					{isLoading ? (
						<div className="flex justify-center py-8">
							<LoaderCircleIcon className="animate-spin size-10 opacity-60" />
						</div>
					) : (
						<>
							{pool && health && (
								<Alert className="pb-3 shrink-0">
									<HealthIcon className="size-4" />
									<AlertTitle>
										<Trans>Pool Health</Trans>: {health}
									</AlertTitle>
									{pool.status && <AlertDescription>{pool.status}</AlertDescription>}
									{pool.scrub?.state && (
										<AlertDescription>
											Scrub: {pool.scrub.state}
											{pool.scrub.progress ? ` (${pool.scrub.progress})` : ""}
											{pool.scrub.errors ? `, ${pool.scrub.errors} errors` : ""}
										</AlertDescription>
									)}
								</Alert>
							)}
							{pool?.vdevs?.length || pool?.datasets?.length ? (
								<>
									{pool.vdevs?.length ? <VdevTable vdevs={pool.vdevs} /> : null}
									<DatasetTable datasets={pool.datasets ?? []} />
								</>
							) : (
								!isLoading && (
									<div className="py-8 text-center text-sm text-muted-foreground">
										<Trans>No detail data for this pool.</Trans>
									</div>
								)
							)}
						</>
					)}
				</div>
			</SheetContent>
		</Sheet>
	)
}

const raidFields = "id,system,name,state,type,attributes,capacity,updated"

export default function ZfsTable({ systemId }: { systemId?: string }) {
	const [zfsPools, setZfsPools] = useState<ZfsPoolRecord[]>()
	const [raidDevices, setRaidDevices] = useState<RaidDevice[]>()
	const [globalFilter, setGlobalFilter] = useState("")
	const { pagination, onPaginationChange, resetPageIndex } = usePagination()
	const tableSettings = useTableSettings({
		colsKey: "zfsCols",
		sortKey: "zfsSortMode",
		defaultSort: [{ id: "name", desc: false }],
		onSortingChange: resetPageIndex,
	})
	const [activePoolId, setActivePoolId] = useState<string | null>(null)
	const [sheetOpen, setSheetOpen] = useState(false)
	const [refreshingId, setRefreshingId] = useState<string | null>(null)

	useEffect(() => {
		let disposed = false
		let unsubscribe: () => void = () => {}
		// fetch initial records
		pb.collection<ZfsPoolRecord>("zfs_pools")
			.getFullList({
				filter: systemId ? pb.filter("system={:id}", { id: systemId }) : "",
				sort: "name",
				fields: ZFS_POOL_FIELDS,
			})
			.then((records) => !disposed && setZfsPools(records))
			.catch((error) => {
				console.error("Failed to fetch ZFS pools:", error)
				// still mark the list as loaded so RAID rows can show
				if (!disposed) setZfsPools([])
			})

		// subscribe to realtime updates
		const pbOptions = systemId ? { filter: `system="${systemId}"` } : undefined
		;(async () => {
			try {
				const unsubscribeNow = await pb.collection<ZfsPoolRecord>("zfs_pools").subscribe(
					"*",
					(event) => {
						const record = event.record as ZfsPoolRecord
						setZfsPools((current) => {
							const pools = current ?? []
							const matchesSystemScope = !systemId || record.system === systemId
							if (event.action === "delete") {
								return pools.filter((pool) => pool.id !== record.id)
							}
							if (!matchesSystemScope) {
								return pools.filter((pool) => pool.id !== record.id)
							}
							const existingIndex = pools.findIndex((pool) => pool.id === record.id)
							if (existingIndex === -1) {
								return [record, ...pools]
							}
							const next = [...pools]
							next[existingIndex] = record
							return next
						})
					},
					pbOptions
				)
				if (disposed) {
					unsubscribeNow()
				} else {
					unsubscribe = unsubscribeNow
				}
			} catch (error) {
				console.error("Failed to subscribe to ZFS pool updates:", error)
			}
		})()

		return () => {
			disposed = true
			unsubscribe?.()
		}
	}, [systemId])

	useEffect(() => {
		const controller = new AbortController()
		let active = true
		let unsubscribe: (() => Promise<void>) | undefined
		pb.collection<RaidDevice>("smart_devices")
			.getFullList({
				filter: systemId
					? pb.filter("system = {:system} && type = {:type}", { system: systemId, type: "mdraid" })
					: pb.filter("type = {:type}", { type: "mdraid" }),
				fields: raidFields,
				sort: "name",
				signal: controller.signal,
				// the SMART table fetches smart_devices at the same time; without this the
				// SDK auto-cancels one of the two requests and the RAID rows never load
				requestKey: null,
			})
			.then((rows) => {
				if (active) setRaidDevices(rows)
			})
			.catch((error: { isAbort?: boolean }) => {
				if (active && !error.isAbort) setRaidDevices([])
			})
		;(async () => {
			try {
				const unsubscribeThis = await pb.collection<RaidDevice>("smart_devices").subscribe(
					"*",
					(event) => {
						setRaidDevices((current) =>
							applyRaidDevices(current ?? [], event.action, event.record, systemId ?? event.record.system)
						)
					},
					{
						filter: systemId
							? pb.filter("system = {:system} && type = {:type}", { system: systemId, type: "mdraid" })
							: pb.filter("type = {:type}", { type: "mdraid" }),
					}
				)
				if (!active) {
					await unsubscribeThis()
					return
				}
				unsubscribe = unsubscribeThis
			} catch (error) {
				console.error("Failed to subscribe to RAID updates:", error)
			}
		})()
		return () => {
			active = false
			controller.abort()
			unsubscribe?.()
		}
	}, [systemId])

	const refreshSystem = useCallback(async (systemId: string) => {
		try {
			await pb.send("/api/beszel/zfs/refresh", {
				method: "POST",
				query: { system: systemId },
			})
		} catch (error) {
			console.error("Failed to refresh ZFS pools:", error)
		}
	}, [])

	const handleRowRefresh = useCallback(
		async (pool: ZfsPoolRecord) => {
			if (!pool.system) return
			setRefreshingId(pool.id)
			try {
				await refreshSystem(pool.system)
			} finally {
				setRefreshingId((id) => (id === pool.id ? null : id))
			}
		},
		[refreshSystem]
	)

	const actionColumn = useMemo<ColumnDef<StoragePoolRow>>(
		() => ({
			id: "actions",
			enableSorting: false,
			enableHiding: false,
			header: () => (
				<span className="sr-only">
					<Trans>Actions</Trans>
				</span>
			),
			cell: ({ row }) => {
				const pool = row.original
				if (pool.kind === "raid") return null
				const isRowRefreshing = refreshingId === pool.id

				return (
					<div className="flex justify-end">
						<DropdownMenu>
							<DropdownMenuTrigger asChild>
								<Button
									variant="ghost"
									size="icon"
									className="size-10"
									onClick={(event) => event.stopPropagation()}
									onMouseDown={(event) => event.stopPropagation()}
								>
									<span className="sr-only">
										<Trans>Open menu</Trans>
									</span>
									<MoreHorizontalIcon className="w-5" />
								</Button>
							</DropdownMenuTrigger>
							<DropdownMenuContent align="end" onClick={(event) => event.stopPropagation()}>
								<DropdownMenuItem
									onClick={(event) => {
										event.stopPropagation()
										handleRowRefresh(pool)
									}}
									disabled={isRowRefreshing}
								>
									<RefreshCwIcon className={cn("me-2.5 size-4", isRowRefreshing && "animate-spin")} />
									<Trans>Refresh</Trans>
								</DropdownMenuItem>
							</DropdownMenuContent>
						</DropdownMenu>
					</div>
				)
			},
		}),
		[refreshingId, handleRowRefresh]
	)

	const tableColumns = useMemo(() => {
		return isReadOnlyUser() ? columns : [...columns, actionColumn]
	}, [actionColumn])

	const pools = useMemo(() => {
		const rows = (zfsPools ?? []).map(asPoolRow)
		const arrays = (raidDevices ?? []).map(asRaidRow)
		return [...rows, ...arrays]
	}, [zfsPools, raidDevices])

	const table = useReactTable({
		data: pools,
		columns: tableColumns,
		getCoreRowModel: getCoreRowModel(),
		getSortedRowModel: getSortedRowModel(),
		getFilteredRowModel: getFilteredRowModel(),
		getPaginationRowModel: getPaginationRowModel(),
		autoResetPageIndex: false,
		onPaginationChange,
		state: {
			sorting: tableSettings.sorting,
			columnVisibility: tableSettings.columnVisibility,
			globalFilter,
			pagination,
		},
		onSortingChange: tableSettings.onSortingChange,
		onColumnVisibilityChange: tableSettings.onColumnVisibilityChange,
		onGlobalFilterChange: (value) => {
			setGlobalFilter(value)
			resetPageIndex()
		},
		globalFilterFn: (row, _columnId, filterValue) => {
			const pool = row.original
			return matchesTableFilter(
				filterValue,
				pool.display_name,
				pool.name,
				poolType(pool),
				pool.kind === "raid" && pool.raidStatus ? raidHealthLabel(pool.raidStatus.health) : pool.health,
				pool.raidStatus?.level,
				pool.raidStatus?.sync
			)
		},
	})
	const rows = table.getRowModel().rows

	// Hide the table on system pages until both lists have loaded, and when both are empty.
	if (systemId && (zfsPools === undefined || raidDevices === undefined || (!pools.length && !globalFilter))) {
		return null
	}

	const openSheet = (pool: StoragePoolRow) => {
		setActivePoolId(pool.id)
		setSheetOpen(true)
	}

	return (
		<div>
			<Card className="@container w-full px-3 py-5 sm:py-6 sm:px-6">
				<CardHeader className="p-0 mb-3 sm:mb-4">
					<div className="grid md:flex gap-x-5 gap-y-3 w-full items-end">
						<div className="px-2 sm:px-1">
							<CardTitle className="mb-2">Storage Pools</CardTitle>
							{zfsPools && zfsPools.length > 0 && (
								<CardDescription className="flex">
									<Trans>Click on a pool to view vdev and dataset details.</Trans>
								</CardDescription>
							)}
						</div>
						<div className="flex gap-2 ms-auto w-full md:w-auto">
							<TableFilterInput value={globalFilter} onChange={table.setGlobalFilter} />
							<TableSettingsMenu table={table} />
						</div>
					</div>
				</CardHeader>
				<div className="h-min max-h-[calc(100dvh-17rem)] max-w-full relative overflow-auto rounded-md border">
					<Table>
						<TableHeader className="sticky top-0 z-50 w-full border-b-2">
							{table.getHeaderGroups().map((headerGroup) => (
								<TableRow key={headerGroup.id}>
									{headerGroup.headers.map((header) => (
										<TableHead key={header.id} className="px-2">
											{header.isPlaceholder ? null : flexRender(header.column.columnDef.header, header.getContext())}
										</TableHead>
									))}
								</TableRow>
							))}
						</TableHeader>
						<TableBody>
							{rows.map((row) => (
								<TableRow
									key={row.id}
									data-state={row.getIsSelected() && "selected"}
									className={row.original.kind === "raid" ? undefined : "cursor-pointer"}
									onClick={() => {
										if (row.original.kind === "raid") return
										openSheet(row.original)
									}}
								>
									{row.getVisibleCells().map((cell) => (
										<TableCell key={cell.id}>{flexRender(cell.column.columnDef.cell, cell.getContext())}</TableCell>
									))}
								</TableRow>
							))}
						</TableBody>
					</Table>
				</div>
				<DataTablePagination table={table} showSelected={false} />
			</Card>
			<PoolSheet poolId={activePoolId} open={sheetOpen} onOpenChange={setSheetOpen} />
		</div>
	)
}
