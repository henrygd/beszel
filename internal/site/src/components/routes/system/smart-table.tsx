import { t } from "@lingui/core/macro"
import {
	type AggregationFn,
	type ColumnDef,
	type ColumnFiltersState,
	type ExpandedState,
	type Row,
	type SortingFn,
	type Table as TableType,
	flexRender,
	getCoreRowModel,
	getExpandedRowModel,
	getFilteredRowModel,
	getGroupedRowModel,
	getPaginationRowModel,
	getSortedRowModel,
	useReactTable,
} from "@tanstack/react-table"
import {
	Activity,
	Box,
	Clock,
	GroupIcon,
	HardDrive,
	BinaryIcon,
	RotateCwIcon,
	LoaderCircleIcon,
	CheckCircle2Icon,
	XCircleIcon,
	ArrowLeftRightIcon,
	MoreHorizontalIcon,
	RefreshCwIcon,
	ServerIcon,
	Trash2Icon,
} from "lucide-react"
import { Card, CardHeader, CardTitle, CardDescription } from "@/components/ui/card"
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from "@/components/ui/sheet"
import { DataTablePagination, usePagination } from "@/components/ui/data-table-pagination"
import {
	sortableHeader,
	TableFilterInput,
	TableSettingsMenu,
	TableSettingsSection,
	useTableSettings,
} from "@/components/ui/data-table-settings"
import { GroupNameCell, GroupRow, isInGroup, mapGroupedRows } from "@/components/ui/table-grouping"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { isReadOnlyUser, pb, queueUserSettings } from "@/lib/api"
import type { SmartDeviceRecord, SmartAttribute } from "@/types"
import {
	formatBytes,
	toFixedFloat,
	formatTemperature,
	cn,
	secondsToString,
	hourWithSeconds,
	formatShortDate,
	formatNumber,
	matchesTableFilter,
} from "@/lib/utils"
import { Trans } from "@lingui/react/macro"
import { useStore } from "@nanostores/react"
import { $allSystemsById, $userSettings } from "@/lib/stores"
import { ThermometerIcon } from "@/components/ui/icons"
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { Separator } from "@/components/ui/separator"
import {
	DropdownMenu,
	DropdownMenuCheckboxItem,
	DropdownMenuContent,
	DropdownMenuItem,
	DropdownMenuSeparator,
	DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { memo, useCallback, useMemo, useEffect, useState } from "react"
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip"

// Column definition for S.M.A.R.T. attributes table
export const smartColumns: ColumnDef<SmartAttribute>[] = [
	{
		accessorKey: "id",
		header: "ID",
	},
	{
		accessorFn: (row) => row.n,
		header: "Name",
	},
	{
		accessorFn: (row) => {
			if (!row.rs && (row.n === "DataUnitsWritten" || row.n === "DataUnitsRead")) {
				return formatDataUnits(Number(row.rv ?? 0))
			}
			return row.rs || row.rv?.toString()
		},
		header: "Value",
	},
	{
		accessorKey: "v",
		header: "Normalized",
	},
	{
		accessorKey: "w",
		header: "Worst",
	},
	{
		accessorKey: "t",
		header: "Threshold",
	},
	{
		// accessorFn: (row) => row.wf,
		accessorKey: "wf",
		header: "Failing",
	},
]

// Function to format capacity display
function formatCapacity(bytes: number): string {
	const { value, unit } = formatBytes(bytes)
	return `${toFixedFloat(value, value >= 10 ? 1 : 2)} ${unit}`
}

// Function to format NVMe data units
// (1 unit = 1000 * 512 bytes) as a human-readable size
function formatDataUnits(units: number): string {
	return formatCapacity(units * 1000 * 512)
}

const SMART_DEVICE_FIELDS = "id,system,name,model,state,capacity,temp,type,hours,cycles,updated"

const stateSeverity = (state: string) => (state === "FAILED" ? 2 : state === "PASSED" ? 0 : 1)

// A system row shows the state of its worst disk
const worstState: AggregationFn<SmartDeviceRecord> = (_columnId, leafRows) =>
	leafRows.reduce((worst, { original }) => {
		return stateSeverity(original.state) > stateSeverity(worst) ? original.state : worst
	}, leafRows[0].original.state)

const getSystemName = (row: Row<SmartDeviceRecord>) => $allSystemsById.get()[row.original.system]?.name ?? ""

// Disks sort by their own text, system rows by system name
const sortByText =
	(key: "name" | "model" | "type"): SortingFn<SmartDeviceRecord> =>
	(a, b) =>
		a.getIsGrouped() ? getSystemName(a).localeCompare(getSystemName(b)) : a.original[key].localeCompare(b.original[key])

export const createColumns = (): ColumnDef<SmartDeviceRecord>[] => [
	{
		id: "system",
		meta: { label: () => t`System`, Icon: ServerIcon },
		accessorFn: (record) => record.system,
		sortingFn: (a, b) => getSystemName(a).localeCompare(getSystemName(b)),
		header: sortableHeader,
		cell: ({ getValue }) => {
			const allSystems = useStore($allSystemsById)
			return <div className="ms-1.5 max-w-44 truncate">{allSystems[getValue() as string]?.name ?? ""}</div>
		},
	},
	{
		accessorKey: "name",
		meta: { label: () => t`Device`, Icon: HardDrive },
		enableHiding: false,
		sortingFn: sortByText("name"),
		header: sortableHeader,
		cell: ({ getValue }) => (
			<div className="font-medium ms-1 max-w-44 truncate" title={getValue() as string}>
				{getValue() as string}
			</div>
		),
		aggregatedCell: ({ row }) => {
			const allSystems = useStore($allSystemsById)
			return <GroupNameCell row={row} label={allSystems[row.original.system]?.name ?? ""} className="ms-1 max-w-52" />
		},
	},
	{
		accessorKey: "model",
		meta: { label: () => t({ message: "Model", comment: "Device model" }), Icon: Box },
		sortingFn: sortByText("model"),
		header: sortableHeader,
		cell: ({ getValue }) => (
			<div className="ms-1 max-w-44 truncate" title={getValue() as string}>
				{getValue() as string}
			</div>
		),
	},
	{
		accessorKey: "capacity",
		meta: { label: () => t`Capacity`, Icon: BinaryIcon },
		aggregationFn: "sum",
		invertSorting: true,
		header: sortableHeader,
		cell: ({ getValue }) => <span className="ms-1">{formatCapacity(getValue() as number)}</span>,
	},
	{
		accessorKey: "state",
		meta: { label: () => t`Status`, Icon: Activity },
		aggregationFn: worstState,
		header: sortableHeader,
		cell: ({ getValue }) => {
			const status = getValue() as string
			return (
				<Badge
					className="ms-1"
					variant={
						status === "PASSED" ? "success" : status === "FAILED" || status === "CRITICAL" ? "danger" : "warning"
					}
				>
					{status}
				</Badge>
			)
		},
	},
	{
		accessorKey: "type",
		meta: { label: () => t`Type`, Icon: ArrowLeftRightIcon },
		sortingFn: sortByText("type"),
		header: sortableHeader,
		cell: ({ getValue }) => (
			<Badge variant="outline" className="ms-1 uppercase">
				{getValue() as string}
			</Badge>
		),
	},
	{
		accessorKey: "hours",
		meta: { label: () => t({ message: "Power On", comment: "Power On Time" }), Icon: Clock },
		aggregationFn: "max",
		invertSorting: true,
		header: sortableHeader,
		cell: ({ getValue }) => {
			const hours = getValue() as number | undefined
			// hours is stored as 0 when the device doesn't report it (e.g. eMMC, mdraid)
			if (!hours) {
				return <div className="text-sm text-muted-foreground ms-1">N/A</div>
			}
			const seconds = hours * 3600
			return (
				<div className="text-sm ms-1">
					<div>{secondsToString(seconds, "hour")}</div>
					<div className="text-muted-foreground text-xs">{secondsToString(seconds, "day")}</div>
				</div>
			)
		},
	},
	{
		accessorKey: "cycles",
		meta: { label: () => t({ message: "Cycles", comment: "Power Cycles" }), Icon: RotateCwIcon },
		aggregationFn: "max",
		invertSorting: true,
		header: sortableHeader,
		cell: ({ getValue }) => {
			const cycles = getValue() as number | undefined
			if (!cycles) {
				return <div className="text-muted-foreground ms-1">N/A</div>
			}
			return <span className="ms-1">{formatNumber(cycles)}</span>
		},
	},
	{
		accessorKey: "temp",
		meta: { label: () => t`Temp`, Icon: ThermometerIcon },
		aggregationFn: "max",
		invertSorting: true,
		header: sortableHeader,
		cell: ({ getValue }) => {
			const temp = getValue() as number | null | undefined
			if (!temp) {
				return <div className="text-muted-foreground ms-1">N/A</div>
			}
			const { value, unit } = formatTemperature(temp)
			return <span className="ms-1">{`${value} ${unit}`}</span>
		},
	},
	// {
	// 	accessorKey: "serial",
	// 	sortingFn: (a, b) => a.original.serial.localeCompare(b.original.serial),
	// 	header: ({ column }) => <HeaderButton column={column} name={t`Serial Number`} Icon={HashIcon} />,
	// 	cell: ({ getValue }) => <span className="ms-1.5">{getValue() as string}</span>,
	// },
	// {
	// 	accessorKey: "firmware",
	// 	sortingFn: (a, b) => a.original.firmware.localeCompare(b.original.firmware),
	// 	header: ({ column }) => <HeaderButton column={column} name={t`Firmware`} Icon={CpuIcon} />,
	// 	cell: ({ getValue }) => <span className="ms-1.5">{getValue() as string}</span>,
	// },
	{
		id: "updated",
		meta: { label: () => t`Updated`, Icon: Clock },
		invertSorting: true,
		accessorFn: (record) => record.updated,
		aggregationFn: "max",
		header: sortableHeader,
		cell: ({ getValue }) => {
			const timestamp = getValue() as string
			// if today, use hourWithSeconds, otherwise use formatShortDate
			const formatter =
				new Date(timestamp).toDateString() === new Date().toDateString() ? hourWithSeconds : formatShortDate
			return <span className="ms-1 tabular-nums">{formatter(timestamp)}</span>
		},
	},
]


export default function DisksTable({ systemId }: { systemId?: string }) {
	const [columnFilters, setColumnFilters] = useState<ColumnFiltersState>([])
	const [rowSelection, setRowSelection] = useState({})
	const [smartDevices, setSmartDevices] = useState<SmartDeviceRecord[] | undefined>(undefined)
	const [activeDiskId, setActiveDiskId] = useState<string | null>(null)
	const [sheetOpen, setSheetOpen] = useState(false)
	const [rowActionState, setRowActionState] = useState<{ type: "refresh" | "delete"; id: string } | null>(null)
	const [globalFilter, setGlobalFilter] = useState("")
	const { pagination, onPaginationChange, resetPageIndex } = usePagination()
	const tableSettings = useTableSettings({
		colsKey: "smartCols",
		sortKey: systemId ? "smartSortModeSystem" : "smartSortMode",
		defaultSort: [{ id: systemId ? "name" : "system", desc: false }],
		onSortingChange: resetPageIndex,
	})

	const { smartGroupBySystem } = useStore($userSettings, { keys: ["smartGroupBySystem"] })
	const groupBySystem = !systemId && !!smartGroupBySystem
	const [expanded, setExpanded] = useState<ExpandedState>({})
	const setGroupBySystem = (value: boolean) => {
		$userSettings.setKey("smartGroupBySystem", value)
		queueUserSettings({ smartGroupBySystem: value })
		resetPageIndex()
	}

	// duplicate the devices to test with more rows
	// if (
	// 	smartDevices?.length &&
	// 	smartDevices.length < 50 &&
	// 	typeof window !== "undefined" &&
	// 	window.location.hostname === "localhost"
	// ) {
	// 	setSmartDevices([...smartDevices, ...smartDevices, ...smartDevices])
	// }

	const openSheet = (disk: SmartDeviceRecord) => {
		setActiveDiskId(disk.id)
		setSheetOpen(true)
	}

	// Fetch smart devices
	useEffect(() => {
		const controller = new AbortController()

		pb.collection<SmartDeviceRecord>("smart_devices")
			.getFullList({
				filter: systemId ? pb.filter("system = {:system}", { system: systemId }) : undefined,
				fields: SMART_DEVICE_FIELDS,
				signal: controller.signal,
			})
			.then(setSmartDevices)
			.catch((err) => {
				if (!err.isAbort) {
					setSmartDevices([])
				}
			})

		return () => controller.abort()
	}, [systemId])

	// Subscribe to updates
	useEffect(() => {
		let disposed = false
		let unsubscribe: (() => void) | undefined
		const pbOptions = systemId
			? { fields: SMART_DEVICE_FIELDS, filter: pb.filter("system = {:system}", { system: systemId }) }
			: { fields: SMART_DEVICE_FIELDS }

		;(async () => {
			try {
				unsubscribe = await pb.collection("smart_devices").subscribe(
					"*",
					(event) => {
						const record = event.record as SmartDeviceRecord
						setSmartDevices((currentDevices) => {
							const devices = currentDevices ?? []
							const matchesSystemScope = !systemId || record.system === systemId

							if (event.action === "delete") {
								return devices.filter((device) => device.id !== record.id)
							}

							if (!matchesSystemScope) {
								// Record moved out of scope; ensure it disappears locally.
								return devices.filter((device) => device.id !== record.id)
							}

							const existingIndex = devices.findIndex((device) => device.id === record.id)
							if (existingIndex === -1) {
								return [record, ...devices]
							}

							const next = [...devices]
							next[existingIndex] = record
							return next
						})
					},
					pbOptions
				)
				// the component may unmount before subscribe() resolves
				if (disposed) unsubscribe()
			} catch (error) {
				console.error("Failed to subscribe to SMART device updates:", error)
			}
		})()

		return () => {
			disposed = true
			unsubscribe?.()
		}
	}, [systemId])

	const handleRowRefresh = useCallback(async (disk: SmartDeviceRecord) => {
		if (!disk.system) return
		setRowActionState({ type: "refresh", id: disk.id })
		try {
			await pb.send("/api/beszel/smart/refresh", {
				method: "POST",
				query: { system: disk.system },
			})
		} catch (error) {
			console.error("Failed to refresh SMART device:", error)
		} finally {
			setRowActionState((state) => (state?.id === disk.id ? null : state))
		}
	}, [])

	const handleDeleteDevice = useCallback(async (disk: SmartDeviceRecord) => {
		setRowActionState({ type: "delete", id: disk.id })
		try {
			await pb.collection("smart_devices").delete(disk.id)
			// setSmartDevices((current) => current?.filter((device) => device.id !== disk.id))
		} catch (error) {
			console.error("Failed to delete SMART device:", error)
		} finally {
			setRowActionState((state) => (state?.id === disk.id ? null : state))
		}
	}, [])

	const actionColumn = useMemo<ColumnDef<SmartDeviceRecord>>(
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
				const disk = row.original
				const isRowRefreshing = rowActionState?.id === disk.id && rowActionState.type === "refresh"
				const isRowDeleting = rowActionState?.id === disk.id && rowActionState.type === "delete"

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
										handleRowRefresh(disk)
									}}
									disabled={isRowRefreshing || isRowDeleting}
								>
									<RefreshCwIcon className={cn("me-2.5 size-4", isRowRefreshing && "animate-spin")} />
									<Trans>Refresh</Trans>
								</DropdownMenuItem>
								<DropdownMenuSeparator />
								<DropdownMenuItem
									onClick={(event) => {
										event.stopPropagation()
										handleDeleteDevice(disk)
									}}
									disabled={isRowDeleting}
								>
									<Trash2Icon className="me-2.5 size-4" />
									<Trans>Delete</Trans>
								</DropdownMenuItem>
							</DropdownMenuContent>
						</DropdownMenu>
					</div>
				)
			},
		}),
		[handleRowRefresh, handleDeleteDevice, rowActionState]
	)

	// Filter columns based on whether systemId is provided
	const tableColumns = useMemo(() => {
		const columns = createColumns()
		const baseColumns = systemId ? columns.filter((col) => col.id !== "system") : columns
		return isReadOnlyUser() ? baseColumns : [...baseColumns, actionColumn]
	}, [systemId, actionColumn])

	const table = useReactTable({
		data: smartDevices || ([] as SmartDeviceRecord[]),
		columns: tableColumns,
		onSortingChange: tableSettings.onSortingChange,
		onColumnVisibilityChange: tableSettings.onColumnVisibilityChange,
		onColumnFiltersChange: setColumnFilters,
		getCoreRowModel: getCoreRowModel(),
		getSortedRowModel: getSortedRowModel(),
		getFilteredRowModel: getFilteredRowModel(),
		getPaginationRowModel: getPaginationRowModel(),
		getGroupedRowModel: getGroupedRowModel(),
		getExpandedRowModel: getExpandedRowModel(),
		// keep systems open across data refreshes
		autoResetExpanded: false,
		// the system is shown on the group row instead
		groupedColumnMode: "remove",
		onExpandedChange: setExpanded,
		autoResetPageIndex: false,
		onPaginationChange,
		onRowSelectionChange: setRowSelection,
		defaultColumn: {
			// no default aggregation (shown as raw text), so group rows only fill columns that define one
			aggregatedCell: undefined,
			aggregationFn: undefined,
		},
		state: {
			sorting: tableSettings.sorting,
			columnVisibility: tableSettings.columnVisibility,
			columnFilters,
			rowSelection,
			globalFilter,
			grouping: groupBySystem ? ["system"] : [],
			expanded,
			pagination,
		},
		onGlobalFilterChange: (value) => {
			setGlobalFilter(value)
			resetPageIndex()
		},
		globalFilterFn: (row, _columnId, filterValue) => {
			const disk = row.original
			return matchesTableFilter(
				filterValue,
				$allSystemsById.get()[disk.system]?.name,
				disk.name,
				disk.model,
				disk.state,
				disk.type
			)
		},
	})
	const rows = table.getRowModel().rows
	const visibleColumns = table.getVisibleLeafColumns()

	// Hide the table on system pages if there's no data, but always show on global page
	if (systemId && !smartDevices?.length && !columnFilters.length) {
		return null
	}

	return (
		<div>
			<Card className="@container w-full px-3 py-5 sm:py-6 sm:px-6">
				<CardHeader className="p-0 mb-3 sm:mb-4">
					<div className="grid md:flex gap-x-5 gap-y-3 w-full items-end">
						<div className="px-2 sm:px-1">
							<CardTitle className="mb-2">S.M.A.R.T.</CardTitle>
							<CardDescription className="flex">
								<Trans>Click on a device to view more information.</Trans>
							</CardDescription>
						</div>
						<div className="flex gap-2 ms-auto w-full md:w-auto">
							<TableFilterInput value={globalFilter} onChange={table.setGlobalFilter} />
							<TableSettingsMenu table={table}>
								{!systemId ? (
									<TableSettingsSection Icon={GroupIcon} title={<Trans>Group By</Trans>}>
										<DropdownMenuCheckboxItem
											onSelect={(e) => e.preventDefault()}
											checked={groupBySystem}
											onCheckedChange={(value) => setGroupBySystem(!!value)}
										>
											<Trans>System</Trans>
										</DropdownMenuCheckboxItem>
									</TableSettingsSection>
								) : null}
							</TableSettingsMenu>
						</div>
					</div>
				</CardHeader>
				<SmartDevicesTable
					table={table}
					rows={rows}
					colLength={visibleColumns.length}
					visibleColumnsKey={visibleColumns.map((column) => column.id).join(",")}
					data={smartDevices}
					openSheet={openSheet}
				/>
				<DataTablePagination table={table} showSelected={false} />
			</Card>
			<DiskSheet diskId={activeDiskId} open={sheetOpen} onOpenChange={setSheetOpen} />
		</div>
	)
}

const SmartDevicesTable = memo(function SmartDevicesTable({
	table,
	rows,
	colLength,
	visibleColumnsKey,
	data,
	openSheet,
}: {
	table: TableType<SmartDeviceRecord>
	rows: Row<SmartDeviceRecord>[]
	colLength: number
	visibleColumnsKey: string
	data: SmartDeviceRecord[] | undefined
	openSheet: (disk: SmartDeviceRecord) => void
}) {
	return (
		<div className="max-w-full relative overflow-auto rounded-md border">
			<table className="w-full text-sm text-nowrap">
				<SmartTableHead table={table} />
				<TableBody>
					{rows.length ? (
						mapGroupedRows(
							rows,
							(row) => (
								<SmartDeviceTableRow
									key={row.id}
									row={row}
									openSheet={openSheet}
									visibleColumnsKey={visibleColumnsKey}
								/>
							),
							(row) => <GroupRow key={row.id} row={row} cellClassName="md:ps-5 py-0" height={65} />
						)
					) : (
						<TableRow>
							<TableCell colSpan={colLength} className="h-37 text-center pointer-events-none">
								{data ? (
									<Trans>No results.</Trans>
								) : (
									<LoaderCircleIcon className="animate-spin size-10 opacity-60 mx-auto" />
								)}
							</TableCell>
						</TableRow>
					)}
				</TableBody>
			</table>
		</div>
	)
})

function SmartTableHead({ table }: { table: TableType<SmartDeviceRecord> }) {
	return (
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
	)
}

const SmartDeviceTableRow = memo(function SmartDeviceTableRow({
	row,
	openSheet,
	visibleColumnsKey: _visibleColumnsKey,
}: {
	row: Row<SmartDeviceRecord>
	openSheet: (disk: SmartDeviceRecord) => void
	// Column visibility doesn't change the row object identity, so this prop exists only
	// to force a re-render (and a fresh row.getVisibleCells() read) when columns are toggled.
	visibleColumnsKey: string
}) {
	return (
		<TableRow
			data-state={row.getIsSelected() && "selected"}
			className="cursor-pointer"
			onClick={() => openSheet(row.original)}
		>
			{row.getVisibleCells().map((cell, i) => (
				<TableCell
					key={cell.id}
					className={cn("md:ps-5 py-0", i === 0 && isInGroup(row) && "ps-10 md:ps-10")}
					style={{
						height: 65,
					}}
				>
					{flexRender(cell.column.columnDef.cell, cell.getContext())}
				</TableCell>
			))}
		</TableRow>
	)
})

function DiskSheet({
	diskId,
	open,
	onOpenChange,
}: {
	diskId: string | null
	open: boolean
	onOpenChange: (open: boolean) => void
}) {
	const [disk, setDisk] = useState<SmartDeviceRecord | null>(null)
	const [isLoading, setIsLoading] = useState(false)

	// Fetch full device record (including attributes) when sheet opens
	useEffect(() => {
		if (!diskId) {
			setDisk(null)
			return
		}
		// Only fetch when opening, not when closing (keeps data visible during close animation)
		if (!open) return
		setIsLoading(true)
		pb.collection<SmartDeviceRecord>("smart_devices")
			.getOne(diskId)
			.then(setDisk)
			.catch(() => setDisk(null))
			.finally(() => setIsLoading(false))
	}, [open, diskId])

	const smartAttributes = disk?.attributes || []

	// Find all attributes where when failed is not empty
	const failedAttributes = smartAttributes.filter((attr) => attr.wf && attr.wf.trim() !== "")

	// Filter columns to only show those that have values in at least one row
	const visibleColumns = useMemo(() => {
		return smartColumns.filter((column) => {
			const accessorKey = "accessorKey" in column ? (column.accessorKey as keyof SmartAttribute | undefined) : undefined
			if (!accessorKey) {
				return true
			}
			// Check if any row has a non-empty value for this column
			return smartAttributes.some((attr) => {
				return attr[accessorKey] !== undefined
			})
		})
	}, [smartAttributes])

	const table = useReactTable({
		data: smartAttributes,
		columns: visibleColumns,
		getCoreRowModel: getCoreRowModel(),
	})

	const unknown = "Unknown"
	const deviceName = disk?.name || unknown
	const model = disk?.model || unknown
	const capacity = disk?.capacity ? formatCapacity(disk.capacity) : unknown
	const serialNumber = disk?.serial
	const firmwareVersion = disk?.firmware
	const status = disk?.state || unknown
	const healthReasons = [
		...(disk?.smart_health?.critical_reasons ?? []),
		...(disk?.smart_health?.warning_reasons ?? []),
	]

	return (
		<Sheet open={open} onOpenChange={onOpenChange}>
			<SheetContent className="w-full sm:max-w-220 gap-0">
				<SheetHeader className="mb-0 border-b">
					<SheetTitle>
						<Trans>S.M.A.R.T. Details</Trans> - {deviceName}
					</SheetTitle>
					<SheetDescription className="flex flex-wrap items-center gap-x-2 gap-y-1">
						{model}
						<Separator orientation="vertical" className="h-2.5 bg-muted-foreground opacity-70" />
						{capacity}
						{serialNumber && (
							<>
								<Separator orientation="vertical" className="h-2.5 bg-muted-foreground opacity-70" />
								<Tooltip>
									<TooltipTrigger asChild>
										<span>{serialNumber}</span>
									</TooltipTrigger>
									<TooltipContent>
										<Trans>Serial Number</Trans>
									</TooltipContent>
								</Tooltip>
							</>
						)}
						{firmwareVersion && (
							<>
								<Separator orientation="vertical" className="h-2.5 bg-muted-foreground opacity-70" />
								<Tooltip>
									<TooltipTrigger asChild>
										<span>{firmwareVersion}</span>
									</TooltipTrigger>
									<TooltipContent>
										<Trans>Firmware</Trans>
									</TooltipContent>
								</Tooltip>
							</>
						)}
					</SheetDescription>
				</SheetHeader>
				<div className="flex-1 overflow-hidden p-4 flex flex-col gap-4">
					{isLoading ? (
						<div className="flex justify-center py-8">
							<LoaderCircleIcon className="animate-spin size-10 opacity-60" />
						</div>
					) : (
						<>
							<Alert className="pb-3 shrink-0">
								{status === "PASSED" ? <CheckCircle2Icon className="size-4" /> : <XCircleIcon className="size-4" />}
								<AlertTitle>
									<Trans>S.M.A.R.T. Self-Test</Trans>: {status}
								</AlertTitle>
								{failedAttributes.length > 0 && (
									<AlertDescription>
										<Trans>Failed Attributes:</Trans> {failedAttributes.map((attr) => attr.n).join(", ")}
									</AlertDescription>
								)}
								{healthReasons.length > 0 && (
									<AlertDescription>
										<Trans>Triggered by</Trans>: {healthReasons.join("; ")}
									</AlertDescription>
								)}
							</Alert>
							{smartAttributes.length > 0 ? (
								<div className="rounded-md border min-h-0 flex flex-col">
									<Table>
										<TableHeader className="sticky top-0 z-10">
											{table.getHeaderGroups().map((headerGroup) => (
												<TableRow key={headerGroup.id}>
													{headerGroup.headers.map((header) => (
														<TableHead key={header.id}>
															{header.isPlaceholder
																? null
																: flexRender(header.column.columnDef.header, header.getContext())}
														</TableHead>
													))}
												</TableRow>
											))}
										</TableHeader>
										<TableBody>
											{table.getRowModel().rows.map((row) => {
												// Check if the attribute is failed
												const isFailedAttribute = row.original.wf && row.original.wf.trim() !== ""

												return (
													<TableRow key={row.id} className={isFailedAttribute ? "text-red-600 dark:text-red-400" : ""}>
														{row.getVisibleCells().map((cell) => (
															<TableCell key={cell.id}>
																{flexRender(cell.column.columnDef.cell, cell.getContext())}
															</TableCell>
														))}
													</TableRow>
												)
											})}
										</TableBody>
									</Table>
								</div>
							) : (
								<div className="text-center py-8 text-muted-foreground">
									<Trans>No S.M.A.R.T. attributes available for this device.</Trans>
								</div>
							)}
						</>
					)}
				</div>
			</SheetContent>
		</Sheet>
	)
}
