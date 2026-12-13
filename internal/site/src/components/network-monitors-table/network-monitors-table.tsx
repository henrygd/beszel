import {
	getCertDaysLeft,
	getCertExpiryLevel,
	getMonitorProtocolLabel,
	getMonitorStatus,
	getMonitorTarget,
	type MonitorProtocol as Protocol,
	type MonitorStatus,
	PROTOCOL_LABELS,
	PROTOCOLS,
} from "@/lib/network-monitor-utils"
import { t } from "@lingui/core/macro"
import { Trans } from "@lingui/react/macro"
import {
	type ColumnFiltersState,
	type ExpandedState,
	flexRender,
	getCoreRowModel,
	getExpandedRowModel,
	getFilteredRowModel,
	getGroupedRowModel,
	getPaginationRowModel,
	getSortedRowModel,
	type Row,
	type RowSelectionState,
	type Table as TableType,
	useReactTable,
} from "@tanstack/react-table"
import {
	AlertDialog,
	AlertDialogAction,
	AlertDialogCancel,
	AlertDialogContent,
	AlertDialogDescription,
	AlertDialogFooter,
	AlertDialogHeader,
	AlertDialogTitle,
} from "@/components/ui/alert-dialog"
import { Button, buttonVariants } from "@/components/ui/button"
import { lazy, memo, Suspense, useCallback, useEffect, useMemo, useState } from "react"
import { getMonitorColumns } from "@/components/network-monitors-table/network-monitors-columns"
import { Card, CardHeader, CardTitle } from "@/components/ui/card"
import { DataTablePagination, usePagination } from "@/components/ui/data-table-pagination"
import { SelectionToolbar, selectionDeleteClassName } from "@/components/ui/data-table-selection"
import {
	TableFilterInput,
	TableSettingsMenu,
	TableSettingsSection,
	useTableSettings,
} from "@/components/ui/data-table-settings"
import { DropdownMenuCheckboxItem, DropdownMenuRadioGroup, DropdownMenuRadioItem } from "@/components/ui/dropdown-menu"
import { GroupRow, isInGroup, mapGroupedRows } from "@/components/ui/table-grouping"
import { TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { useToast } from "@/components/ui/use-toast"
import { isReadOnlyUser, pb, queueUserSettings } from "@/lib/api"
import { SystemStatus } from "@/lib/enums"
import { $allSystemsById, $direction, $userSettings, getUserChartTime } from "@/lib/stores"
import { cn, formatShortDate, matchesTableFilter, parseSemVer } from "@/lib/utils"
import type { ChartOptions, MonitorCertInfo, NetworkMonitorRecord } from "@/types"
import { AddMonitorDialog, EditMonitorDialog, MonitorMultiSelect, SystemMultiSelect } from "./monitor-dialog"
import {
	ArrowLeftRightIcon,
	ChartLineIcon,
	CrosshairIcon,
	EthernetPortIcon,
	FilterIcon,
	GlobeIcon,
	GroupIcon,
	LandmarkIcon,
	Layers2Icon,
	LayoutGridIcon,
	LayoutListIcon,
	LoaderCircleIcon,
	PauseCircleIcon,
	PlayCircleIcon,
	ServerIcon,
	ShieldCheckIcon,
	Trash2Icon,
} from "lucide-react"
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from "@/components/ui/sheet"
import ChartTimeSelect from "@/components/charts/chart-time-select"
import { LossChart, AvgMinMaxResponseChart, ResponseChart } from "@/components/routes/system/charts/monitors-charts"
import { getMonitorCompareState } from "@/lib/monitor-compare"
import { useCompareMonitors, useNetworkMonitorStats } from "@/lib/use-network-monitors"
import { useStore } from "@nanostores/react"
import { atom, subscribeKeys } from "nanostores"
import { Separator } from "../ui/separator"
import { $router, Link } from "../router"
import { getPagePath } from "@nanostores/router"

const NetworkMonitorsCharts = lazy(() => import("./network-monitors-charts"))

type MonitorView = "table" | "charts"

function MonitorSelectionToolbar({
	monitors,
	onSetEnabled,
	onDelete,
	onClear,
}: {
	monitors: NetworkMonitorRecord[]
	onSetEnabled: (monitors: NetworkMonitorRecord[], enabled: boolean) => Promise<void>
	onDelete: (monitors: NetworkMonitorRecord[]) => void
	onClear: () => void
}) {
	// Resuming probes each monitor before the hub responds, so block repeat clicks until it finishes.
	const [updating, setUpdating] = useState<"pause" | "resume" | null>(null)
	// A mixed selection shows both buttons, each acting only on the monitors it applies to.
	const active = monitors.filter((monitor) => monitor.enabled)
	const paused = monitors.filter((monitor) => !monitor.enabled)
	const setEnabled = async (action: "pause" | "resume") => {
		setUpdating(action)
		try {
			await onSetEnabled(action === "pause" ? active : paused, action === "resume")
		} finally {
			setUpdating(null)
		}
	}
	return (
		<SelectionToolbar count={monitors.length} onClear={onClear}>
			{active.length > 0 && (
				<Button variant="outline" disabled={!!updating} onClick={() => setEnabled("pause")}>
					{updating === "pause" ? (
						<LoaderCircleIcon className="size-4 animate-spin" />
					) : (
						<PauseCircleIcon className="size-4" />
					)}
					<span className="ms-1.5">
						<Trans>Pause</Trans>
					</span>
				</Button>
			)}
			{paused.length > 0 && (
				<Button variant="outline" disabled={!!updating} onClick={() => setEnabled("resume")}>
					{updating === "resume" ? (
						<LoaderCircleIcon className="size-4 animate-spin" />
					) : (
						<PlayCircleIcon className="size-4" />
					)}
					<span className="ms-1.5">
						<Trans>Resume</Trans>
					</span>
				</Button>
			)}
			<Button
				variant="outline"
				className={selectionDeleteClassName}
				disabled={!!updating}
				onClick={() => onDelete(monitors)}
			>
				<Trash2Icon className="size-4" />
				<span className="ms-1.5">
					<Trans>Delete</Trans>
				</span>
			</Button>
		</SelectionToolbar>
	)
}

export default function NetworkMonitorsTableNew({
	systemId,
	monitors,
	isLoading,
}: {
	systemId?: string
	monitors: NetworkMonitorRecord[]
	isLoading: boolean
}) {
	const [columnFilters, setColumnFilters] = useState<ColumnFiltersState>([])
	const [rowSelection, setRowSelection] = useState<RowSelectionState>({})
	const [globalFilter, setGlobalFilter] = useState("")
	const { pagination, onPaginationChange, resetPageIndex } = usePagination()
	const tableSettings = useTableSettings({
		colsKey: "monitorCols",
		sortKey: systemId ? "monitorSortModeSystem" : "monitorSortMode",
		defaultSort: [{ id: systemId ? "target" : "system", desc: false }],
		onSortingChange: resetPageIndex,
	})
	const [statusFilter, setStatusFilter] = useState<MonitorStatus | "all">("all")
	const [hiddenProtocols, setHiddenProtocols] = useState<Set<Protocol>>(() => new Set())
	const toggleProtocol = useCallback(
		(protocol: Protocol, visible: boolean) => {
			setHiddenProtocols((prev) => {
				const next = new Set(prev)
				if (visible) next.delete(protocol)
				else next.add(protocol)
				return next
			})
			resetPageIndex()
		},
		[resetPageIndex]
	)
	// The charts dashboard is only offered for all systems' monitors.
	const [view, setView] = useState<MonitorView>(
		() =>
			$userSettings.get().monitorView ??
			(JSON.parse(localStorage.getItem("besz-monitor-view") || "null") as MonitorView | null) ??
			"table"
	)
	const showCharts = !systemId && view === "charts"
	const [deleteOpen, setDeleteOpen] = useState(false)
	const [pendingDelete, setPendingDelete] = useState<NetworkMonitorRecord[]>([])
	const [editingMonitor, setEditingMonitor] = useState<NetworkMonitorRecord>()

	const { toast } = useToast()
	const canManageMonitors = !isReadOnlyUser()

	// Apply the server's view once settings load (handles incognito / new devices)
	useEffect(() => {
		let applied = false
		return subscribeKeys($userSettings, ["monitorView"], ({ monitorView }) => {
			if (!applied && monitorView !== undefined) {
				applied = true
				setView(monitorView)
			}
		})
	}, [])

	const handleViewChange = useCallback((value: string) => {
		const next = value as MonitorView
		setView(next)
		localStorage.setItem("besz-monitor-view", JSON.stringify(next))
		$userSettings.setKey("monitorView", next)
		queueUserSettings({ monitorView: next })
	}, [])

	const runMonitorBatch = useCallback(
		async (ids: string[], enqueue: (batch: ReturnType<typeof pb.createBatch>, id: string) => void) => {
			// All batches share one SDK request key, so disable auto-cancel or overlapping batches abort each other.
			let batch = pb.createBatch()
			let inBatch = 0
			for (const id of ids) {
				enqueue(batch, id)
				if (++inBatch >= 20) {
					await batch.send({ requestKey: null })
					batch = pb.createBatch()
					inBatch = 0
				}
			}
			if (inBatch) {
				await batch.send({ requestKey: null })
			}
		},
		[]
	)

	const handleDeleteRequest = useCallback((monitorsToDelete: NetworkMonitorRecord[]) => {
		if (!monitorsToDelete.length) {
			return
		}
		setPendingDelete(monitorsToDelete)
		setDeleteOpen(true)
	}, [])

	const handleConfirmDelete = async () => {
		setDeleteOpen(false)
		const ids = pendingDelete.map((monitor) => monitor.id)
		if (!ids.length) {
			return
		}

		try {
			if (ids.length === 1) {
				await pb.collection("network_monitors").delete(ids[0])
			} else {
				await runMonitorBatch(ids, (batch, id) => batch.collection("network_monitors").delete(id))
			}
			setPendingDelete([])
			setRowSelection({})
		} catch (err: unknown) {
			toast({
				variant: "destructive",
				title: t`Error`,
				description: (err as Error)?.message || t`Failed to delete monitors.`,
			})
		}
	}

	const handleSetEnabled = useCallback(
		async (monitorsToUpdate: NetworkMonitorRecord[], enabled: boolean) => {
			if (!monitorsToUpdate.length) {
				return
			}

			const pendingUpdates = monitorsToUpdate.filter((monitor) => monitor.enabled !== enabled)
			if (!pendingUpdates.length) {
				return
			}

			// Selection is kept so the toolbar can toggle back or chain another action.
			try {
				if (pendingUpdates.length === 1) {
					await pb.collection("network_monitors").update(pendingUpdates[0].id, { enabled })
					return
				}
				await runMonitorBatch(
					pendingUpdates.map((monitor) => monitor.id),
					(batch, id) => batch.collection("network_monitors").update(id, { enabled })
				)
			} catch (err: unknown) {
				toast({
					variant: "destructive",
					title: t`Error`,
					description: (err as Error)?.message || t`Failed to update monitors.`,
				})
			}
		},
		[runMonitorBatch, toast]
	)

	const columns = useMemo(() => {
		let columns = getMonitorColumns({
			onEdit: setEditingMonitor,
			onDelete: handleDeleteRequest,
			onSetEnabled: handleSetEnabled,
		})
		columns = systemId ? columns.filter((col) => col.id !== "system") : columns
		columns = canManageMonitors ? columns : columns.filter((col) => col.id !== "actions" && col.id !== "select")
		return columns
	}, [canManageMonitors, handleDeleteRequest, handleSetEnabled, systemId])

	const systems = useStore($allSystemsById)
	const filteredMonitors = useMemo(() => {
		if (statusFilter === "all" && !hiddenProtocols.size) return monitors
		return monitors.filter(
			(monitor) =>
				!hiddenProtocols.has(monitor.protocol) &&
				(statusFilter === "all" || getMonitorStatus(monitor, systems[monitor.system]?.status) === statusFilter)
		)
	}, [monitors, statusFilter, hiddenProtocols, systems])

	// Names are unique per system, so grouping by name only applies to the all-systems table.
	const canGroupByName = !systemId && monitors.some((monitor) => monitor.name)
	const { monitorGroupByName } = useStore($userSettings, { keys: ["monitorGroupByName"] })
	const groupByName = canGroupByName && !!monitorGroupByName
	const [expanded, setExpanded] = useState<ExpandedState>({})
	const setGroupByName = (value: boolean) => {
		$userSettings.setKey("monitorGroupByName", value)
		queueUserSettings({ monitorGroupByName: value })
		resetPageIndex()
	}

	const table = useReactTable({
		data: filteredMonitors,
		columns,
		getRowId: (row) => row.id,
		getCoreRowModel: getCoreRowModel(),
		getSortedRowModel: getSortedRowModel(),
		getFilteredRowModel: getFilteredRowModel(),
		getPaginationRowModel: getPaginationRowModel(),
		getGroupedRowModel: getGroupedRowModel(),
		getExpandedRowModel: getExpandedRowModel(),
		// keep groups open across data refreshes
		autoResetExpanded: false,
		// the name is shown on the group row instead
		groupedColumnMode: "remove",
		onExpandedChange: setExpanded,
		autoResetPageIndex: false,
		onPaginationChange,
		onSortingChange: tableSettings.onSortingChange,
		onColumnFiltersChange: setColumnFilters,
		onColumnVisibilityChange: tableSettings.onColumnVisibilityChange,
		onRowSelectionChange: setRowSelection,
		defaultColumn: {
			sortUndefined: "last",
			size: 900,
			minSize: 0,
			// no default aggregation (shown as raw text), so group rows only fill columns that define one
			aggregatedCell: undefined,
			aggregationFn: undefined,
		},
		state: {
			sorting: tableSettings.sorting,
			columnFilters,
			columnVisibility: tableSettings.columnVisibility,
			rowSelection,
			globalFilter,
			grouping: groupByName ? ["name"] : [],
			expanded,
			pagination,
		},
		onGlobalFilterChange: (value) => {
			setGlobalFilter(value)
			resetPageIndex()
		},
		globalFilterFn: (row, _columnId, filterValue) => {
			const monitor = row.original
			const systemName = $allSystemsById.get()[monitor.system]?.name
			// Include the raw target so searches for the hidden URL scheme still match.
			return matchesTableFilter(
				filterValue,
				monitor.name,
				getMonitorTarget(monitor),
				monitor.target,
				monitor.protocol,
				systemName
			)
		},
	})

	const rows = table.getRowModel().rows
	const selectedMonitors = table.getFilteredSelectedRowModel().rows.map((row) => row.original)
	// Same rows as the table, so the text and status filters apply to the charts too (but not pagination).
	const filteredRows = table.getPrePaginationRowModel().rows
	const chartMonitors = useMemo(() => filteredRows.map((row) => row.original), [filteredRows])
	const visibleColumns = table.getVisibleLeafColumns()
	const visibleColumnsKey = visibleColumns.map((column) => column.id).join(",")

	const card = (
		<Card className="@container w-full px-3 py-5 sm:py-6 sm:px-6">
			<CardHeader className={cn("p-0", !showCharts && "mb-3 sm:mb-4")}>
				<div className="grid md-lg:flex gap-x-5 gap-y-3 w-full items-end">
					<div className="px-2 sm:px-1">
						<CardTitle className="mb-2">
							<Trans>Network Monitors</Trans>
						</CardTitle>
						<div className="text-sm text-muted-foreground flex items-center flex-wrap">
							<Trans>Response time monitoring from agents.</Trans>
						</div>
					</div>
					<div className="md-lg:ms-auto flex items-center gap-2">
						{canManageMonitors && selectedMonitors.length > 0 && (
							<MonitorSelectionToolbar
								monitors={selectedMonitors}
								onSetEnabled={handleSetEnabled}
								onDelete={handleDeleteRequest}
								onClear={() => setRowSelection({})}
							/>
						)}
						{monitors.length > 0 && (
							<TableFilterInput
								value={globalFilter}
								onChange={table.setGlobalFilter}
								className="md-lg:flex-none md-lg:w-64"
							/>
						)}
						<TableSettingsMenu table={table} columnSections={!showCharts}>
							{[
								!systemId && (
									<TableSettingsSection key="layout" Icon={LayoutGridIcon} title={<Trans>Layout</Trans>}>
										<DropdownMenuRadioGroup value={view} onValueChange={handleViewChange}>
											<DropdownMenuRadioItem value="table" onSelect={(e) => e.preventDefault()} className="gap-2">
												<LayoutListIcon className="size-4" />
												<Trans>Table</Trans>
											</DropdownMenuRadioItem>
											<DropdownMenuRadioItem value="charts" onSelect={(e) => e.preventDefault()} className="gap-2">
												<ChartLineIcon className="size-4" />
												<Trans>Charts</Trans>
											</DropdownMenuRadioItem>
										</DropdownMenuRadioGroup>
									</TableSettingsSection>
								),
								<TableSettingsSection key="status" Icon={FilterIcon} title={<Trans>Status</Trans>}>
									<DropdownMenuRadioGroup
										value={statusFilter}
										onValueChange={(value) => {
											setStatusFilter(value as MonitorStatus | "all")
											resetPageIndex()
										}}
									>
										<DropdownMenuRadioItem value="all" onSelect={(e) => e.preventDefault()}>
											<Trans>All</Trans>
										</DropdownMenuRadioItem>
										<DropdownMenuRadioItem value="up" onSelect={(e) => e.preventDefault()}>
											<Trans>Up</Trans>
										</DropdownMenuRadioItem>
										<DropdownMenuRadioItem value="down" onSelect={(e) => e.preventDefault()}>
											<Trans>Down</Trans>
										</DropdownMenuRadioItem>
										<DropdownMenuRadioItem value="pending" onSelect={(e) => e.preventDefault()}>
											<Trans>Pending</Trans>
										</DropdownMenuRadioItem>
										<DropdownMenuRadioItem value="paused" onSelect={(e) => e.preventDefault()}>
											<Trans>Paused</Trans>
										</DropdownMenuRadioItem>
									</DropdownMenuRadioGroup>
								</TableSettingsSection>,
								<TableSettingsSection key="protocol" Icon={ArrowLeftRightIcon} title={<Trans>Protocol</Trans>}>
									{PROTOCOLS.map((protocol) => (
										<DropdownMenuCheckboxItem
											key={protocol}
											onSelect={(e) => e.preventDefault()}
											checked={!hiddenProtocols.has(protocol)}
											onCheckedChange={(checked) => toggleProtocol(protocol, !!checked)}
										>
											{PROTOCOL_LABELS[protocol]}
										</DropdownMenuCheckboxItem>
									))}
								</TableSettingsSection>,
								canGroupByName && !showCharts && (
									<TableSettingsSection key="group" Icon={GroupIcon} title={<Trans>Group By</Trans>}>
										<DropdownMenuCheckboxItem
											onSelect={(e) => e.preventDefault()}
											checked={groupByName}
											onCheckedChange={(value) => setGroupByName(!!value)}
										>
											<Trans>Name</Trans>
										</DropdownMenuCheckboxItem>
									</TableSettingsSection>
								),
							].filter(Boolean)}
						</TableSettingsMenu>
						{canManageMonitors ? <AddMonitorDialog systemId={systemId} monitors={monitors} /> : null}
						{canManageMonitors ? (
							<EditMonitorDialog
								systemId={systemId}
								monitor={editingMonitor}
								open={!!editingMonitor}
								setOpen={(open) => {
									if (!open) {
										setEditingMonitor(undefined)
									}
								}}
							/>
						) : null}
						<AlertDialog
							open={deleteOpen}
							onOpenChange={(open) => {
								setDeleteOpen(open)
								if (!open) {
									setPendingDelete([])
								}
							}}
						>
							<AlertDialogContent>
								<AlertDialogHeader>
									<AlertDialogTitle>
										<Trans>Are you sure?</Trans>
									</AlertDialogTitle>
									<AlertDialogDescription>
										<Trans>This will permanently delete all selected records from the database.</Trans>
									</AlertDialogDescription>
								</AlertDialogHeader>
								<AlertDialogFooter>
									<AlertDialogCancel>
										<Trans>Cancel</Trans>
									</AlertDialogCancel>
									<AlertDialogAction
										className={cn(buttonVariants({ variant: "destructive" }))}
										onClick={handleConfirmDelete}
									>
										<Trans>Continue</Trans>
									</AlertDialogAction>
								</AlertDialogFooter>
							</AlertDialogContent>
						</AlertDialog>
					</div>
				</div>
			</CardHeader>
			{!showCharts && (
				<>
					<div className="rounded-md">
						<NetworkMonitorsTable
							table={table}
							rows={rows}
							monitors={monitors}
							colLength={visibleColumns.length}
							visibleColumnsKey={visibleColumnsKey}
							rowSelection={rowSelection}
							isLoading={isLoading}
							includesAllSystems={!systemId}
						/>
					</div>
					<DataTablePagination table={table} />
				</>
			)}
		</Card>
	)

	if (!showCharts) return card

	// Like the system page: the header card, then tabs and chart cards on the page background.
	return (
		<div className="grid gap-4">
			{card}
			<Suspense fallback={<LoaderCircleIcon className="animate-spin size-10 opacity-60 mx-auto my-12" />}>
				<NetworkMonitorsCharts monitors={chartMonitors} />
			</Suspense>
		</div>
	)
}

const NetworkMonitorsTable = memo(function NetworkMonitorTable({
	table,
	rows,
	monitors,
	colLength,
	visibleColumnsKey,
	rowSelection,
	isLoading,
	includesAllSystems,
}: {
	table: TableType<NetworkMonitorRecord>
	rows: Row<NetworkMonitorRecord>[]
	/** Every monitor, including ones the status filter hides, for the sheet and its comparisons. */
	monitors: NetworkMonitorRecord[]
	colLength: number
	visibleColumnsKey: string
	rowSelection: RowSelectionState
	isLoading: boolean
	/** The table lists every system's monitors, so the sheet can compare without fetching. */
	includesAllSystems: boolean
}) {
	const [sheetOpen, setSheetOpen] = useState(false)
	const [activeMonitorId, setActiveMonitorId] = useState<string | null>(null)
	const activeMonitor = activeMonitorId ? monitors.find((monitor) => monitor.id === activeMonitorId) : undefined
	const openSheet = useCallback((monitor: NetworkMonitorRecord) => {
		setActiveMonitorId(monitor.id)
		setSheetOpen(true)
	}, [])

	return (
		<div className="max-w-full relative overflow-auto border rounded-md">
			<table className="text-sm w-full h-full text-nowrap">
				<NetworkMonitorTableHead table={table} />
				<TableBody>
					{rows.length ? (
						mapGroupedRows(
							rows,
							(row) => (
								<NetworkMonitorTableRow
									key={row.id}
									row={row}
									isSelected={row.getIsSelected()}
									rowSelection={rowSelection}
									visibleColumnsKey={visibleColumnsKey}
									openSheet={openSheet}
								/>
							),
							(row) => <GroupRow key={row.id} row={row} cellClassName="py-0" />
						)
					) : (
						<TableRow>
							<TableCell colSpan={colLength} className="h-37 text-center pointer-events-none">
								{isLoading ? (
									<LoaderCircleIcon className="animate-spin size-10 opacity-60 mx-auto" />
								) : (
									<Trans>No results.</Trans>
								)}
							</TableCell>
						</TableRow>
					)}
				</TableBody>
			</table>
			<NetworkMonitorSheet
				open={sheetOpen}
				onOpenChange={(nextOpen) => {
					setSheetOpen(nextOpen)
				}}
				monitor={activeMonitor}
				monitors={monitors}
				includesAllSystems={includesAllSystems}
			/>
		</div>
	)
})

function NetworkMonitorTableHead({ table }: { table: TableType<NetworkMonitorRecord> }) {
	return (
		<TableHeader className="sticky top-0 z-50 w-full border-b-2">
			{table.getHeaderGroups().map((headerGroup) => (
				<tr key={headerGroup.id}>
					{headerGroup.headers.map((header) => {
						return (
							<TableHead className="px-2" key={header.id}>
								{header.isPlaceholder ? null : flexRender(header.column.columnDef.header, header.getContext())}
							</TableHead>
						)
					})}
				</tr>
			))}
		</TableHeader>
	)
}

const NetworkMonitorTableRow = memo(function NetworkMonitorTableRow({
	row,
	isSelected,
	rowSelection: _rowSelection,
	// Column visibility doesn't change the row object identity, so this prop exists only
	// to force a re-render (and a fresh row.getVisibleCells() read) when columns are toggled.
	visibleColumnsKey: _visibleColumnsKey,
	openSheet,
}: {
	row: Row<NetworkMonitorRecord>
	isSelected: boolean
	// Menus depend on the entire selection, including changes to other rows.
	rowSelection: RowSelectionState
	visibleColumnsKey: string
	openSheet: (monitor: NetworkMonitorRecord) => void
}) {
	const system = useStore($allSystemsById)[row.original.system]
	return (
		<TableRow
			data-state={isSelected && "selected"}
			className={cn("cursor-pointer transition-opacity", {
				"opacity-50": system?.status === SystemStatus.Paused,
			})}
			onClick={() => openSheet(row.original)}
		>
			{row.getVisibleCells().map((cell, i, cells) => (
				<TableCell
					key={cell.id}
					// indent the first cell after the checkbox under its group row
					className={cn("py-0", isInGroup(row) && i === (cells[0]?.column.id === "select" ? 1 : 0) && "ps-8")}
					style={{
						width: `${cell.column.getSize()}px`,
						height: 54,
					}}
				>
					{flexRender(cell.column.columnDef.cell, cell.getContext())}
				</TableCell>
			))}
		</TableRow>
	)
})

function NetworkMonitorSheet({
	open,
	onOpenChange,
	monitor,
	monitors,
	includesAllSystems,
}: {
	open: boolean
	onOpenChange: (open: boolean) => void
	monitor?: NetworkMonitorRecord
	monitors: NetworkMonitorRecord[]
	includesAllSystems: boolean
}) {
	if (!monitor) {
		return null
	}

	return (
		<NetworkMonitorSheetContent
			key={monitor.system}
			open={open}
			onOpenChange={onOpenChange}
			monitor={monitor}
			monitors={monitors}
			includesAllSystems={includesAllSystems}
		/>
	)
}

const certExpiryTextColors = { ok: "", warning: "text-yellow-600 dark:text-yellow-500", critical: "text-red-500" }

function CertExpiry({ cert }: { cert: MonitorCertInfo }) {
	const daysLeft = getCertDaysLeft(cert)
	const expires = formatShortDate(new Date(cert.expires).toISOString())
	const level = getCertExpiryLevel(daysLeft)
	return (
		<>
			<Separator orientation="vertical" className="h-2.5 bg-muted-foreground opacity-70" />
			<ShieldCheckIcon className={cn("size-3.5 text-muted-foreground -me-1", certExpiryTextColors[level])} />
			<span className={certExpiryTextColors[level]}>
				{daysLeft < 0 ? <Trans>Certificate expired {expires}</Trans> : <Trans>Certificate expires {expires}</Trans>}
			</span>
			{cert.issuer && (
				<>
					<Separator orientation="vertical" className="h-2.5 bg-muted-foreground opacity-70" />
					<LandmarkIcon className="size-3.5 text-muted-foreground -me-0.5" />
					<span>{cert.issuer}</span>
				</>
			)}
		</>
	)
}

function NetworkMonitorSheetContent({
	open,
	onOpenChange,
	monitor,
	monitors,
	includesAllSystems,
}: {
	open: boolean
	onOpenChange: (open: boolean) => void
	monitor: NetworkMonitorRecord
	/** Table monitors; used to find other targets on the same system to compare against. */
	monitors: NetworkMonitorRecord[]
	/** Whether `monitors` covers every system, so other systems' monitors needn't be fetched. */
	includesAllSystems: boolean
}) {
	// Keep monitor exploration independent of the system charts' time range.
	const [chartTimeStore] = useState(() => {
		const defaultTime = getUserChartTime()
		return atom(defaultTime === "1m" ? "1h" : defaultTime)
	})
	const chartTime = useStore(chartTimeStore)
	const direction = useStore($direction)
	const systems = useStore($allSystemsById)
	const system = systems[monitor.system]

	const [compareTargetIds, setCompareTargetIds] = useState<Set<string>>(() => new Set())
	const [compareSystemIds, setCompareSystemIds] = useState<Set<string>>(() => new Set())
	// Scoped to this sheet so a filter doesn't carry over to other monitors' sheets.
	const [compareFilterStore, setCompareFilterStore] = useState(() => atom(""))
	// The sheet is keyed by system (to keep the time range), so reset comparison state per monitor.
	const [compareMonitorId, setCompareMonitorId] = useState(monitor.id)
	if (compareMonitorId !== monitor.id) {
		setCompareMonitorId(monitor.id)
		setCompareSystemIds(new Set())
		setCompareTargetIds(new Set())
		setCompareFilterStore(atom(""))
	}
	// Other systems' monitors come from the table when it lists every system, otherwise from one fetch.
	const fetchedMonitors = useCompareMonitors(monitor.system, monitor.protocol, open && !includesAllSystems)
	const compare = useMemo(
		() =>
			getMonitorCompareState({
				monitor,
				localMonitors: monitors,
				otherMonitors: includesAllSystems ? monitors : fetchedMonitors,
				selectedSystemIds: compareSystemIds,
				selectedTargetIds: compareTargetIds,
				getSystemName: (id) => systems[id]?.name ?? id,
			}),
		[monitor, monitors, includesAllSystems, fetchedMonitors, compareSystemIds, compareTargetIds, systems]
	)
	const { compareMonitors } = compare
	const comparing = compareMonitors.length > 1

	const monitorStats = useNetworkMonitorStats({
		systemId: monitor.system,
		monitorIds: comparing ? compareMonitors.map((m) => m.id) : [monitor.id],
		interval: monitor.interval,
		chartTime,
		enabled: open,
	})

	const chartData = useMemo<ChartOptions>(
		() => ({
			agentVersion: parseSemVer(system?.info?.v),
			orientation: direction === "rtl" ? "right" : "left",
			chartTime,
		}),
		[system?.info?.v, direction, chartTime]
	)
	const hasMonitorStats = comparing
		? monitorStats.some((record) => record.stats != null)
		: monitorStats.some((record) => record.stats?.[monitor.id] != null)
	// The IP version is shown in the description row, and so is a tcp monitor's port.
	const monitorLabel = monitor.protocol === "tcp" ? monitor.target : getMonitorTarget({ ...monitor, ipVersion: 0 })

	return (
		<Sheet open={open} onOpenChange={onOpenChange}>
			<SheetContent className="w-full sm:max-w-220 overflow-auto p-4 sm:p-6">
				<SheetHeader className="mb-0 border-b p-0 pb-4">
					<SheetTitle>{monitor.name || monitorLabel}</SheetTitle>
					<SheetDescription className="flex flex-wrap items-center gap-x-2 gap-y-1">
						<ServerIcon className="size-3.5 text-muted-foreground" />
						<Link className="hover:underline" href={getPagePath($router, "system", { id: system?.id ?? "" })}>
							{system?.name ?? ""}
						</Link>
						{monitor.name && (
							<>
								<Separator orientation="vertical" className="h-2.5 bg-muted-foreground opacity-70" />
								<CrosshairIcon className="size-3.5 text-muted-foreground" />
								<span className="break-all">{monitor.target}</span>
							</>
						)}
						<Separator orientation="vertical" className="h-2.5 bg-muted-foreground opacity-70" />
						<ArrowLeftRightIcon className="size-3.5 text-muted-foreground -me-0.5" />
						{getMonitorProtocolLabel(monitor).toUpperCase()}
						{!!monitor.ipVersion && (
							<>
								<Separator orientation="vertical" className="h-2.5 bg-muted-foreground opacity-70" />
								<Layers2Icon className="size-3.5 text-muted-foreground" />
								<span>IPv{monitor.ipVersion}</span>
							</>
						)}
						{monitor.protocol === "tcp" && monitor.port > 0 && (
							<>
								<Separator orientation="vertical" className="h-2.5 bg-muted-foreground opacity-70" />
								<EthernetPortIcon className="size-3.5 text-muted-foreground" />
								<span>{monitor.port}</span>
							</>
						)}
						{monitor.protocol === "dns" && monitor.server && (
							<>
								<Separator orientation="vertical" className="h-2.5 bg-muted-foreground opacity-70" />
								<GlobeIcon className="size-3.5 text-muted-foreground" />
								<span>{monitor.server}</span>
							</>
						)}
						{monitor.certInfo?.expires ? <CertExpiry cert={monitor.certInfo} /> : null}
					</SheetDescription>
				</SheetHeader>
				<div className="grid gap-4">
					<div className="flex flex-wrap items-center gap-2">
						<ChartTimeSelect
							className="bg-card flex-1 min-w-0 basis-full sm:basis-0"
							agentVersion={chartData.agentVersion}
							chartTimeStore={chartTimeStore}
							allowRealtime={false}
						/>
						<MonitorMultiSelect
							id="monitor-compare-targets"
							className="flex-1 min-w-0 basis-full sm:basis-0 bg-card"
							monitors={compare.targetOptions}
							selectedMonitorIds={compare.selectedTargetIds}
							onChange={setCompareTargetIds}
							disabled={compare.targetOptions.length === 0}
							canSelectMore={compare.canAddTarget}
							placeholder={t`Compare with other targets`}
						/>
						<SystemMultiSelect
							id="monitor-compare-systems"
							className="flex-1 min-w-0 basis-full sm:basis-0 bg-card"
							systemIds={compare.systemOptions}
							selectedSystemIds={compare.selectedSystemIds}
							onChange={setCompareSystemIds}
							disabled={compare.systemOptions.length === 0}
							canSelectMore={compare.canAddSystem}
							placeholder={t`Compare with other systems`}
						/>
					</div>
					{comparing ? (
						<>
							<ResponseChart
								monitorStats={monitorStats}
								grid={false}
								monitors={compareMonitors}
								chartData={chartData}
								empty={!hasMonitorStats}
								getLabel={compare.getLabel}
								filterStore={compareFilterStore}
							/>
							<LossChart
								monitorStats={monitorStats}
								grid={false}
								monitors={compareMonitors}
								chartData={chartData}
								empty={!hasMonitorStats}
								getLabel={compare.getLabel}
								filterStore={compareFilterStore}
							/>
						</>
					) : (
						<>
							<AvgMinMaxResponseChart
								monitorStats={monitorStats}
								monitor={monitor}
								chartData={chartData}
								empty={!hasMonitorStats}
							/>
							<LossChart
								monitorStats={monitorStats}
								grid={false}
								monitors={[monitor]}
								chartData={chartData}
								empty={!hasMonitorStats}
								showFilter={false}
							/>
						</>
					)}
				</div>
			</SheetContent>
		</Sheet>
	)
}
