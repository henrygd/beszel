import { t } from "@lingui/core/macro"
import { Trans } from "@lingui/react/macro"
import {
	flexRender,
	getCoreRowModel,
	getFilteredRowModel,
	getPaginationRowModel,
	getSortedRowModel,
	type RowSelectionState,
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
import { useCallback, useMemo, useState } from "react"
import { Card, CardHeader, CardTitle } from "@/components/ui/card"
import { DataTablePagination, usePagination } from "@/components/ui/data-table-pagination"
import { SelectionToolbar, selectionDeleteClassName } from "@/components/ui/data-table-selection"
import { TableFilterInput, TableSettingsMenu, useTableSettings } from "@/components/ui/data-table-settings"
import { TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { useToast } from "@/components/ui/use-toast"
import { isReadOnlyUser, pb } from "@/lib/api"
import { SystemStatus } from "@/lib/enums"
import { $allSystemsById, $direction, getUserChartTime } from "@/lib/stores"
import { cn, formatShortDate, matchesTableFilter, parseSemVer } from "@/lib/utils"
import type { ChartData, ChartTimes, SpeedtestRecord } from "@/types"
import { canRunSpeedtest, DEFAULT_HIDDEN_SPEEDTEST_COLUMNS, getSpeedtestColumns } from "./speedtests-columns"
import { AddSpeedtestDialog, EditSpeedtestDialog } from "./speedtest-dialog"
import {
	GaugeIcon,
	GlobeIcon,
	LoaderCircleIcon,
	PauseCircleIcon,
	PlayCircleIcon,
	RadioTowerIcon,
	RefreshCwIcon,
	ServerIcon,
	Trash2Icon,
} from "lucide-react"
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from "@/components/ui/sheet"
import ChartTimeSelect from "@/components/charts/chart-time-select"
import { SpeedtestCharts } from "@/components/routes/system/charts/speedtest-charts"
import { MultiSelect, SystemMultiSelect } from "@/components/network-monitors-table/monitor-dialog"
import { getSpeedtestCompareState } from "@/lib/speedtest-compare"
import { useCompareSpeedtests, useSpeedtestStats } from "@/lib/use-speedtests"
import { getSpeedtestServerLabel } from "@/lib/speedtest-utils"
import { formatSpeedtestSchedule } from "@/lib/speedtest-schedule-text"
import { useStore } from "@nanostores/react"
import { atom } from "nanostores"
import { Separator } from "../ui/separator"
import { $router, Link } from "../router"
import { getPagePath } from "@nanostores/router"

function SpeedtestSelectionToolbar({
	speedtests,
	onRunNow,
	onSetEnabled,
	onDelete,
	onClear,
}: {
	speedtests: SpeedtestRecord[]
	onRunNow: (speedtests: SpeedtestRecord[]) => Promise<void>
	onSetEnabled: (speedtests: SpeedtestRecord[], enabled: boolean) => Promise<void>
	onDelete: (speedtests: SpeedtestRecord[]) => void
	onClear: () => void
}) {
	const systems = useStore($allSystemsById)
	const [pendingAction, setPendingAction] = useState<"run" | "pause" | "resume" | null>(null)
	// A mixed selection shows every button, each acting only on the speedtests it applies to.
	const runnable = speedtests.filter((speedtest) => canRunSpeedtest(speedtest, systems[speedtest.system]))
	const active = speedtests.filter((speedtest) => speedtest.enabled)
	const paused = speedtests.filter((speedtest) => !speedtest.enabled)
	const actions = [
		{
			id: "run",
			Icon: GaugeIcon,
			label: <Trans>Run now</Trans>,
			targets: runnable,
			action: () => onRunNow(runnable),
		},
		{
			id: "pause",
			Icon: PauseCircleIcon,
			label: <Trans>Pause</Trans>,
			targets: active,
			action: () => onSetEnabled(active, false),
		},
		{
			id: "resume",
			Icon: PlayCircleIcon,
			label: <Trans>Resume</Trans>,
			targets: paused,
			action: () => onSetEnabled(paused, true),
		},
	] as const
	// Four labeled buttons don't fit on phones, so only their icons show there.
	const labelClassName = "ms-1.5 max-sm:sr-only"
	return (
		<SelectionToolbar count={speedtests.length} onClear={onClear}>
			{actions.map(({ id, Icon, label, targets, action }) => {
				if (!targets.length) return null
				const ActionIcon = pendingAction === id ? LoaderCircleIcon : Icon
				return (
					<Button
						key={id}
						variant="outline"
						disabled={!!pendingAction}
						onClick={async () => {
							setPendingAction(id)
							await action()
							setPendingAction(null)
						}}
					>
						<ActionIcon className={cn("size-4", pendingAction === id && "animate-spin")} />
						<span className={labelClassName}>{label}</span>
					</Button>
				)
			})}
			<Button
				variant="outline"
				className={selectionDeleteClassName}
				disabled={!!pendingAction}
				onClick={() => onDelete(speedtests)}
			>
				<Trash2Icon className="size-4" />
				<span className={labelClassName}>
					<Trans>Delete</Trans>
				</span>
			</Button>
		</SelectionToolbar>
	)
}

export default function SpeedtestsTable({
	systemId,
	speedtests,
	isLoading,
}: {
	systemId?: string
	speedtests: SpeedtestRecord[]
	isLoading: boolean
}) {
	const [rowSelection, setRowSelection] = useState<RowSelectionState>({})
	const [globalFilter, setGlobalFilter] = useState("")
	const { pagination, onPaginationChange, resetPageIndex } = usePagination()
	const tableSettings = useTableSettings({
		colsKey: "speedtestCols",
		sortKey: systemId ? "speedtestSortModeSystem" : "speedtestSortMode",
		defaultSort: [{ id: systemId ? "server" : "system", desc: false }],
		onSortingChange: resetPageIndex,
	})
	const columnVisibility = useMemo(
		() => ({ ...DEFAULT_HIDDEN_SPEEDTEST_COLUMNS, ...tableSettings.columnVisibility }),
		[tableSettings.columnVisibility]
	)
	const [pendingDeleteIds, setPendingDeleteIds] = useState<string[]>([])
	const [editingSpeedtest, setEditingSpeedtest] = useState<SpeedtestRecord>()
	const [activeSpeedtestId, setActiveSpeedtestId] = useState<string>()
	const [sheetOpen, setSheetOpen] = useState(false)
	const activeSpeedtest = speedtests.find((speedtest) => speedtest.id === activeSpeedtestId)

	const { toast } = useToast()
	const canManage = !isReadOnlyUser()

	const showError = useCallback(
		(err: unknown) => toast({ variant: "destructive", title: t`Error`, description: (err as Error)?.message }),
		[toast]
	)

	const runBatch = useCallback(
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

	const handleDeleteRequest = useCallback(
		(toDelete: SpeedtestRecord[]) => setPendingDeleteIds(toDelete.map((speedtest) => speedtest.id)),
		[]
	)

	const handleBulkDelete = async () => {
		const ids = pendingDeleteIds
		setPendingDeleteIds([])
		try {
			await runBatch(ids, (batch, id) => batch.collection("speedtests").delete(id))
			setRowSelection({})
		} catch (err) {
			showError(err)
		}
	}

	const handleSetEnabled = useCallback(
		async (toUpdate: SpeedtestRecord[], enabled: boolean) => {
			// Selection is kept so the toolbar can toggle back or chain another action.
			const ids = toUpdate.filter((speedtest) => speedtest.enabled !== enabled).map((speedtest) => speedtest.id)
			try {
				await runBatch(ids, (batch, id) => batch.collection("speedtests").update(id, { enabled }))
			} catch (err) {
				showError(err)
			}
		},
		[runBatch, showError]
	)

	const handleRunNow = useCallback(
		async (toRun: SpeedtestRecord[]) => {
			try {
				for (const speedtest of toRun) {
					await pb.send("/api/beszel/speedtest/run", {
						method: "POST",
						query: { id: speedtest.id },
						requestKey: null,
					})
				}
				toast({
					title: toRun.length > 1 ? t`Speedtests started` : t`Speedtest started`,
					description: t`Results appear once the test finishes, usually within a minute or two.`,
				})
			} catch (err) {
				showError(err)
			}
		},
		[showError, toast]
	)

	const columns = useMemo(() => {
		let columns = getSpeedtestColumns({
			onEdit: setEditingSpeedtest,
			onDelete: handleDeleteRequest,
			onSetEnabled: handleSetEnabled,
			onRunNow: handleRunNow,
		})
		if (systemId) columns = columns.filter((col) => col.id !== "system")
		if (!canManage) columns = columns.filter((col) => col.id !== "actions" && col.id !== "select")
		return columns
	}, [canManage, handleDeleteRequest, handleSetEnabled, handleRunNow, systemId])

	const table = useReactTable({
		data: speedtests,
		columns,
		getRowId: (row) => row.id,
		getCoreRowModel: getCoreRowModel(),
		getSortedRowModel: getSortedRowModel(),
		getFilteredRowModel: getFilteredRowModel(),
		getPaginationRowModel: getPaginationRowModel(),
		autoResetPageIndex: false,
		onPaginationChange,
		onSortingChange: tableSettings.onSortingChange,
		onColumnVisibilityChange: tableSettings.onColumnVisibilityChange,
		onRowSelectionChange: setRowSelection,
		defaultColumn: {
			sortUndefined: "last",
			size: 900,
			minSize: 0,
		},
		state: { sorting: tableSettings.sorting, columnVisibility, rowSelection, globalFilter, pagination },
		onGlobalFilterChange: (value) => {
			setGlobalFilter(value)
			resetPageIndex()
		},
		globalFilterFn: (row, _columnId, filterValue) => {
			const speedtest = row.original
			const systemName = $allSystemsById.get()[speedtest.system]?.name
			return matchesTableFilter(filterValue, systemName, getSpeedtestServerLabel(speedtest), speedtest.isp)
		},
	})

	const rows = table.getRowModel().rows
	const selectedSpeedtests = table.getFilteredSelectedRowModel().rows.map((row) => row.original)
	const allSystems = useStore($allSystemsById)

	return (
		<Card className="@container w-full px-3 py-5 sm:py-6 sm:px-6">
			<CardHeader className="p-0 mb-3 sm:mb-4">
				<div className="grid md-lg:flex gap-x-5 gap-y-3 w-full items-end">
					<div className="px-2 sm:px-1">
						<CardTitle className="mb-2">
							<Trans>Speedtests</Trans>
						</CardTitle>
						<div className="text-sm text-muted-foreground flex items-center flex-wrap">
							<Trans>Scheduled bandwidth tests from agents.</Trans>
						</div>
					</div>
					<div className="md-lg:ms-auto flex md-lg:flex-wrap md-lg:justify-end items-center gap-2">
						{canManage && selectedSpeedtests.length > 0 && (
							<SpeedtestSelectionToolbar
								speedtests={selectedSpeedtests}
								onRunNow={handleRunNow}
								onSetEnabled={handleSetEnabled}
								onDelete={handleDeleteRequest}
								onClear={() => setRowSelection({})}
							/>
						)}
						{speedtests.length > 0 && (
							<TableFilterInput
								value={globalFilter}
								onChange={table.setGlobalFilter}
								className="md-lg:flex-none md-lg:w-64"
							/>
						)}
						<TableSettingsMenu table={table} />
						{canManage && <AddSpeedtestDialog systemId={systemId} />}
						{canManage && (
							<EditSpeedtestDialog
								systemId={systemId}
								speedtest={editingSpeedtest}
								open={!!editingSpeedtest}
								setOpen={(open) => {
									if (!open) setEditingSpeedtest(undefined)
								}}
							/>
						)}
						<AlertDialog
							open={pendingDeleteIds.length > 0}
							onOpenChange={(open) => {
								if (!open) setPendingDeleteIds([])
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
										onClick={handleBulkDelete}
									>
										<Trans>Continue</Trans>
									</AlertDialogAction>
								</AlertDialogFooter>
							</AlertDialogContent>
						</AlertDialog>
					</div>
				</div>
			</CardHeader>
			<div className="max-w-full relative overflow-auto border rounded-md">
				<table className="text-sm w-full h-full text-nowrap">
					<TableHeader className="sticky top-0 z-50 w-full border-b-2">
						{table.getHeaderGroups().map((headerGroup) => (
							<tr key={headerGroup.id}>
								{headerGroup.headers.map((header) => (
									<TableHead className="px-2" key={header.id}>
										{header.isPlaceholder ? null : flexRender(header.column.columnDef.header, header.getContext())}
									</TableHead>
								))}
							</tr>
						))}
					</TableHeader>
					<TableBody>
						{rows.length ? (
							rows.map((row) => (
								<TableRow
									key={row.id}
									data-state={row.getIsSelected() && "selected"}
									className={cn("cursor-pointer transition-opacity h-13.5", {
										"opacity-50": allSystems[row.original.system]?.status === SystemStatus.Paused,
									})}
									onClick={() => {
										setActiveSpeedtestId(row.original.id)
										setSheetOpen(true)
									}}
								>
									{row.getVisibleCells().map((cell) => (
										<TableCell key={cell.id} className="py-0" style={{ width: `${cell.column.getSize()}px` }}>
											{flexRender(cell.column.columnDef.cell, cell.getContext())}
										</TableCell>
									))}
								</TableRow>
							))
						) : (
							<TableRow>
								<TableCell
									colSpan={table.getVisibleLeafColumns().length}
									className="h-37 text-center pointer-events-none"
								>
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
			</div>
			<DataTablePagination table={table} />
			{activeSpeedtest && (
				<SpeedtestSheet
					key={activeSpeedtest.id}
					open={sheetOpen}
					onOpenChange={setSheetOpen}
					speedtest={activeSpeedtest}
					speedtests={speedtests}
					includesAllSystems={!systemId}
				/>
			)}
		</Card>
	)
}

/** Pick speedtests by server, e.g. other servers on the same system to compare against. */
function SpeedtestServerMultiSelect({
	speedtests,
	getLabel,
	...props
}: {
	id: string
	speedtests: SpeedtestRecord[]
	getLabel: (speedtest: SpeedtestRecord) => string
	selectedIds: Set<string>
	onChange: (ids: Set<string>) => void
	disabled?: boolean
	className?: string
	canSelectMore?: boolean
}) {
	const options = speedtests
		.map((speedtest) => ({ id: speedtest.id, label: getLabel(speedtest) }))
		.sort((a, b) => a.label.localeCompare(b.label))
	return (
		<MultiSelect
			{...props}
			options={options}
			icon={GlobeIcon}
			placeholder={t`Compare with other servers`}
			searchPlaceholder={t`Search servers`}
			emptyText={<Trans>No servers found.</Trans>}
		/>
	)
}

function SpeedtestSheet({
	open,
	onOpenChange,
	speedtest,
	speedtests,
	includesAllSystems,
}: {
	open: boolean
	onOpenChange: (open: boolean) => void
	speedtest: SpeedtestRecord
	/** Table speedtests; used to find other servers on the same system to compare against. */
	speedtests: SpeedtestRecord[]
	/** Whether `speedtests` covers every system, so other systems' speedtests needn't be fetched. */
	includesAllSystems: boolean
}) {
	// Start from the user's default chart time, but keep it separate from the system charts' time range.
	const [chartTimeStore] = useState(() => {
		const defaultTime = getUserChartTime()
		return atom<ChartTimes>(defaultTime === "1m" ? "1h" : defaultTime)
	})
	const chartTime = useStore(chartTimeStore)
	const direction = useStore($direction)
	const systems = useStore($allSystemsById)
	const system = systems[speedtest.system]

	// The sheet remounts per speedtest, so compare selections never carry over to another one.
	const [compareServerIds, setCompareServerIds] = useState<Set<string>>(() => new Set())
	const [compareSystemIds, setCompareSystemIds] = useState<Set<string>>(() => new Set())
	const [compareFilterStore] = useState(() => atom(""))
	// Other systems' speedtests come from the table when it lists every system, otherwise from one fetch.
	const fetchedSpeedtests = useCompareSpeedtests(speedtest.system, open && !includesAllSystems)
	const compare = useMemo(
		() =>
			getSpeedtestCompareState({
				speedtest,
				speedtests: includesAllSystems ? speedtests : [...speedtests, ...fetchedSpeedtests],
				selectedSystemIds: compareSystemIds,
				selectedServerIds: compareServerIds,
				getSystemName: (id) => systems[id]?.name ?? id,
			}),
		[speedtest, speedtests, includesAllSystems, fetchedSpeedtests, compareSystemIds, compareServerIds, systems]
	)
	const stats = useSpeedtestStats({ speedtests: compare.compareSpeedtests, chartTime, enabled: open })

	const chartData = useMemo<ChartData>(
		() => ({
			agentVersion: parseSemVer(system?.info?.v),
			orientation: direction === "rtl" ? "right" : "left",
			chartTime,
			systemStats: [],
			containerData: [],
		}),
		[system?.info?.v, direction, chartTime]
	)
	const serverLabel = getSpeedtestServerLabel(speedtest) || t`Automatic`

	return (
		<Sheet open={open} onOpenChange={onOpenChange}>
			<SheetContent className="w-full sm:max-w-220 overflow-auto p-4 sm:p-6">
				<SheetHeader className="mb-0 border-b p-0 pb-4">
					<SheetTitle>{serverLabel}</SheetTitle>
					<SheetDescription className="flex flex-wrap items-center gap-x-2 gap-y-1">
						<ServerIcon className="size-3.5 text-muted-foreground" />
						<Link className="hover:underline" href={getPagePath($router, "system", { id: system?.id ?? "" })}>
							{system?.name ?? ""}
						</Link>
						{speedtest.isp && (
							<>
								<Separator orientation="vertical" className="h-2.5 bg-muted-foreground opacity-70" />
								<RadioTowerIcon className="size-3.5 text-muted-foreground -me-0.5" />
								<span>{speedtest.isp}</span>
							</>
						)}
						<Separator orientation="vertical" className="h-2.5 bg-muted-foreground opacity-70" />
						<RefreshCwIcon className="size-3.5 text-muted-foreground -me-0.5" />
						<span title={speedtest.schedule}>{formatSpeedtestSchedule(speedtest.schedule)}</span>
						{speedtest.last_run > 0 && (
							<>
								<Separator orientation="vertical" className="h-2.5 bg-muted-foreground opacity-70" />
								<span>
									<Trans>Last run {formatShortDate(new Date(speedtest.last_run).toISOString())}</Trans>
								</span>
							</>
						)}
					</SheetDescription>
				</SheetHeader>
				<div className="grid xl:grid-cols-2 gap-4">
					<div className="col-span-full flex flex-wrap items-center gap-2">
						<ChartTimeSelect
							className="bg-card flex-1 min-w-0 basis-full sm:basis-0"
							agentVersion={chartData.agentVersion}
							chartTimeStore={chartTimeStore}
							allowRealtime={false}
						/>
						{/* Automatic speedtests only compare with other systems, so the server picker is disabled. */}
						<SpeedtestServerMultiSelect
							id="speedtest-compare-servers"
							className="flex-1 min-w-0 basis-full sm:basis-0 bg-card"
							speedtests={compare.serverOptions}
							getLabel={getSpeedtestServerLabel}
							selectedIds={compare.selectedServerIds}
							onChange={setCompareServerIds}
							disabled={compare.serverOptions.length === 0}
							canSelectMore={compare.canAddServer}
						/>
						<SystemMultiSelect
							id="speedtest-compare-systems"
							className="flex-1 min-w-0 basis-full sm:basis-0 bg-card"
							systemIds={compare.systemOptions}
							selectedSystemIds={compare.selectedSystemIds}
							onChange={setCompareSystemIds}
							disabled={compare.systemOptions.length === 0}
							canSelectMore={compare.canAddSystem}
							placeholder={t`Compare with other systems`}
						/>
					</div>
					{/* A range where every run failed still shows, with each failure marked. */}
					<SpeedtestCharts
						stats={stats}
						speedtests={compare.compareSpeedtests}
						getLabel={compare.getLabel}
						chartData={chartData}
						empty={stats.length === 0}
						filterStore={compareFilterStore}
					/>
				</div>
			</SheetContent>
		</Sheet>
	)
}
