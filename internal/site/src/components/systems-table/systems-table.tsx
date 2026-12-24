import { useLingui as useLinguiContext } from "@lingui/react"
import { Trans, useLingui } from "@lingui/react/macro"
import { useStore } from "@nanostores/react"
import { subscribeKeys } from "nanostores"
import { getPagePath } from "@nanostores/router"
import {
	type ColumnDef,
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
	type Updater,
	type Table as TableType,
	useReactTable,
} from "@tanstack/react-table"
import { EyeIcon, FilterIcon, LayoutGridIcon, LayoutListIcon, LoaderCircleIcon } from "lucide-react"
import { memo, useCallback, useEffect, useMemo, useRef, useState } from "react"
import {
	DropdownMenuCheckboxItem,
	DropdownMenuRadioGroup,
	DropdownMenuRadioItem,
	DropdownMenuSeparator,
} from "@/components/ui/dropdown-menu"
import { DataTablePagination, usePagination } from "@/components/ui/data-table-pagination"
import {
	getColumnLabel,
	TableFilterInput,
	TableSettingsMenu,
	TableSettingsSection,
	useTableSettings,
} from "@/components/ui/data-table-settings"
import { TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { GroupRow, isInGroup } from "@/components/ui/table-grouping"
import { SystemStatus } from "@/lib/enums"
import { queueUserSettings } from "@/lib/api"
import { $downSystems, $pausedSystems, $systems, $systemsLoaded, $upSystems, $userSettings } from "@/lib/stores"
import {
	$collapsedTagGroups,
	$tagFilter,
	$tags,
	compareTags,
	setCollapsedTagGroups,
	systemHasTag,
	tagKey,
	UNTAGGED,
} from "@/lib/tags"
import { cn, runOnce } from "@/lib/utils"
import type { SystemRecord } from "@/types"
import AlertButton from "../alerts/alert-button"
import { $router, Link } from "../router"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "../ui/card"
import { ActionsButton } from "../system-actions-button"
import { SystemsTableColumns, IndicatorDot, useLoadOsDetails } from "./systems-table-columns"
import { SystemTags } from "../tags/tag-badge"
import { TagFilterMenu } from "../tags/tag-filter-menu"
import { getUngroupedTags, TagGroupBar, TagGroupLabel } from "../tags/tag-group-label"

type ViewMode = "table" | "grid"
type StatusFilter = "all" | SystemRecord["status"]

const preloadSystemDetail = runOnce(() => import("@/components/routes/system.tsx"))

/**
 * Sorts tag groups by tag name when sorting by system. Systems without tags have no value
 * there (see the system column's aggregationFn), so sortUndefined keeps them last either way.
 * By other columns with a custom sort, groups keep tag order.
 */
function compareTagGroups(a: Row<SystemRecord>, b: Row<SystemRecord>, columnId: string) {
	if (columnId !== "system") {
		return 0
	}
	return compareTags(String(a.getValue(columnId)), String(b.getValue(columnId)))
}

export default function SystemsTable() {
	const data = useStore($systems)
	const osDetails = useLoadOsDetails()
	const systemsLoaded = useStore($systemsLoaded)
	const downSystems = $downSystems.get()
	const upSystems = $upSystems.get()
	const pausedSystems = $pausedSystems.get()
	const { i18n } = useLingui()
	const [filter, setFilter] = useState<string>("")
	const [statusFilter, setStatusFilter] = useState<StatusFilter>(
		() =>
			$userSettings.get().statusFilter ??
			(JSON.parse(localStorage.getItem("besz-statusFilter") || "null") as StatusFilter | null) ??
			"all"
	)
	const [columnFilters, setColumnFilters] = useState<ColumnFiltersState>([])
	const { pagination, onPaginationChange, resetPageIndex } = usePagination()
	const tagFilter = useStore($tagFilter)
	const allTags = useStore($tags)
	// tags in the filter that some system still has, spelled as shown elsewhere
	const activeTags = useMemo(() => {
		const keys = new Set(tagFilter.map(tagKey))
		return allTags.filter(({ name }) => keys.has(tagKey(name))).map(({ name }) => name)
	}, [tagFilter, allTags])
	const activeTagsKey = activeTags.join(",")
	useEffect(() => resetPageIndex(), [activeTagsKey])
	const tableSettings = useTableSettings({
		colsKey: "cols",
		sortKey: "sortMode",
		defaultSort: [{ id: "system", desc: false }],
		onSortingChange: resetPageIndex,
	})

	// Apply settings from server once they load (handles incognito / new devices)
	const applied = useRef(new Set<string>())
	useEffect(() => {
		return subscribeKeys($userSettings, ["statusFilter", "viewMode"], (vals) => {
			if (!applied.current.has("statusFilter") && vals.statusFilter !== undefined) {
				applied.current.add("statusFilter")
				setStatusFilter(vals.statusFilter)
			}
			if (!applied.current.has("viewMode") && vals.viewMode !== undefined) {
				applied.current.add("viewMode")
				setViewMode(vals.viewMode)
			}
		})
	}, [])

	const handleStatusFilterChange = useCallback(
		(value: string) => {
			const next = value as StatusFilter
			setStatusFilter(next)
			resetPageIndex()
			localStorage.setItem("besz-statusFilter", JSON.stringify(next))
			$userSettings.setKey("statusFilter", next)
			queueUserSettings({ statusFilter: next })
		},
		[resetPageIndex]
	)

	const handleViewModeChange = useCallback((view: string) => {
		const next = view as ViewMode
		setViewMode(next)
		localStorage.setItem("besz-viewMode", JSON.stringify(next))
		$userSettings.setKey("viewMode", next)
		queueUserSettings({ viewMode: next })
	}, [])

	const locale = i18n.locale

	// Filter data based on status and tag filters
	const filteredData = useMemo(() => {
		let systems = data
		if (statusFilter === SystemStatus.Up) {
			systems = Object.values(upSystems)
		} else if (statusFilter === SystemStatus.Down) {
			systems = Object.values(downSystems)
		} else if (statusFilter === SystemStatus.Paused) {
			systems = Object.values(pausedSystems)
		}
		if (activeTags.length) {
			systems = systems.filter((system) => activeTags.some((tag) => systemHasTag(system, tag)))
		}
		// copied so the table sorts by OS again once the OS names load
		return [...systems]
	}, [data, statusFilter, activeTags, osDetails])

	const { systemGroupByTag } = useStore($userSettings, { keys: ["systemGroupByTag"] })
	const groupByTag = allTags.length > 0 && !!systemGroupByTag
	const setGroupByTag = useCallback(
		(value: boolean) => {
			$userSettings.setKey("systemGroupByTag", value)
			queueUserSettings({ systemGroupByTag: value })
			resetPageIndex()
		},
		[resetPageIndex]
	)

	// Grouped by tag, a system is listed once under each of its tags. tableData repeats it, and
	// rowGroups holds the tag of each entry, read by the grouping column through the row index.
	// Groups follow tag order (systems without tags last), unless sorted by an averaged column.
	const rowGroupsRef = useRef<string[]>([])
	const { tableData, groupNames } = useMemo(() => {
		if (!groupByTag) {
			rowGroupsRef.current = []
			return { tableData: filteredData, groupNames: [] as string[] }
		}
		const tableData: SystemRecord[] = []
		const rowGroups: string[] = []
		const groupNames: string[] = []
		const add = (group: string, systems: SystemRecord[]) => {
			if (!systems.length) return
			groupNames.push(group)
			for (const system of systems) {
				tableData.push(system)
				rowGroups.push(group)
			}
		}
		// with a tag filter, show only the groups of the filtered tags
		for (const tag of activeTags.length ? activeTags : allTags.map(({ name }) => name)) {
			add(
				tag,
				filteredData.filter((system) => systemHasTag(system, tag))
			)
		}
		if (!activeTags.length) {
			add(
				UNTAGGED,
				filteredData.filter((system) => !system.tags?.length)
			)
		}
		rowGroupsRef.current = rowGroups
		return { tableData, groupNames }
	}, [groupByTag, filteredData, activeTags, allTags])

	// groups are open unless collapsed, which is remembered by tag
	const collapsedGroups = useStore($collapsedTagGroups)
	const expanded = useMemo<ExpandedState>(() => {
		const collapsed = new Set(collapsedGroups)
		return Object.fromEntries(
			groupNames.filter((name) => !collapsed.has(tagKey(name))).map((name) => [`tag:${name}`, true])
		)
	}, [collapsedGroups, groupNames])
	const onExpandedChange = (updater: Updater<ExpandedState>) => {
		const next = typeof updater === "function" ? updater(expanded) : updater
		const shown = new Set(groupNames.map(tagKey))
		const collapsed = next === true ? [] : groupNames.filter((name) => !next[`tag:${name}`]).map(tagKey)
		// keep groups that aren't shown right now as they were
		setCollapsedTagGroups([...collapsedGroups.filter((key) => !shown.has(key)), ...collapsed])
	}

	const [viewMode, setViewMode] = useState<ViewMode>(
		() =>
			$userSettings.get().viewMode ??
			(JSON.parse(localStorage.getItem("besz-viewMode") || "null") as ViewMode | null) ??
			// show grid view on mobile if there are less than 200 systems (looks better but table is more efficient)
			(window.innerWidth < 1024 && filteredData.length < 200 ? "grid" : "table")
	)

	useEffect(() => {
		if (filter !== undefined) {
			table.getColumn("system")?.setFilterValue(filter)
			resetPageIndex()
		}
	}, [filter])

	const columnDefs = useMemo(() => {
		const columns = SystemsTableColumns(viewMode)
		if (!groupByTag) {
			return columns
		}
		return [
			...columns.map((def): ColumnDef<SystemRecord> => {
				const column: ColumnDef<SystemRecord> =
					def.id === "system"
						? {
								...def,
								// a group's tag, or undefined for systems without tags
								aggregationFn: (_, leafRows) => rowGroupsRef.current[leafRows[0]?.index] || undefined,
							}
						: def
				const { sortingFn } = column
				if (typeof sortingFn !== "function") {
					return column
				}
				// custom sorts read row.original, which for a group is just its first system
				return {
					...column,
					sortingFn: (a, b, columnId) =>
						a.getIsGrouped() ? compareTagGroups(a, b, columnId) : sortingFn(a, b, columnId),
				}
			}),
			{
				id: "tag",
				accessorFn: (_, index) => rowGroupsRef.current[index],
				enableHiding: false,
				enableSorting: false,
			},
		]
	}, [viewMode, groupByTag])

	const table = useReactTable({
		data: tableData,
		columns: columnDefs,
		// a system is in tableData once per tag when grouped, so the id includes the tag
		getRowId: (system, index) => (groupByTag ? `${rowGroupsRef.current[index]}:${system.id}` : system.id),
		getCoreRowModel: getCoreRowModel(),
		getGroupedRowModel: getGroupedRowModel(),
		getExpandedRowModel: getExpandedRowModel(),
		// the tag is shown on the group row instead
		groupedColumnMode: "remove",
		// pages hold whole groups, so a group is never split across pages
		paginateExpandedRows: false,
		autoResetExpanded: false,
		onExpandedChange,
		onSortingChange: tableSettings.onSortingChange,
		getSortedRowModel: getSortedRowModel(),
		onColumnFiltersChange: setColumnFilters,
		getFilteredRowModel: getFilteredRowModel(),
		getPaginationRowModel: getPaginationRowModel(),
		autoResetPageIndex: false,
		onPaginationChange,
		onColumnVisibilityChange: tableSettings.onColumnVisibilityChange,
		state: {
			sorting: tableSettings.sorting,
			columnFilters,
			columnVisibility: tableSettings.columnVisibility,
			pagination,
			grouping: groupByTag ? ["tag"] : [],
			expanded,
		},
		defaultColumn: {
			invertSorting: true,
			sortUndefined: "last",
			minSize: 0,
			size: 900,
			maxSize: 900,
			// Group rows only fill columns that define an aggregatedCell. Their value is null rather than
			// undefined, since sortUndefined would order groups arbitrarily when both are undefined.
			aggregationFn: () => null,
			aggregatedCell: () => null,
		},
	})

	const rows = table.getRowModel().rows
	const visibleColumns = table.getVisibleLeafColumns()

	const [upSystemsLength, downSystemsLength, pausedSystemsLength] = useMemo(() => {
		return [Object.values(upSystems).length, Object.values(downSystems).length, Object.values(pausedSystems).length]
	}, [upSystems, downSystems, pausedSystems])

	const CardHead = useMemo(() => {
		return (
			<CardHeader className="p-0 mb-3 sm:mb-4">
				<div className="grid md:flex gap-x-5 gap-y-3 w-full items-end">
					<div className="px-2 sm:px-1">
						<CardTitle className="mb-2">
							<Trans>All Systems</Trans>
						</CardTitle>
						<CardDescription className="flex">
							<Trans>Click on a system to view more information.</Trans>
						</CardDescription>
					</div>

					<div className="flex gap-2 ms-auto w-full md:w-auto">
						<TableFilterInput value={filter} onChange={setFilter} />
						<TagFilterMenu activeTags={activeTags} />
						<TableSettingsMenu table={table}>
							<TableSettingsSection Icon={LayoutGridIcon} title={<Trans>Layout</Trans>}>
								<DropdownMenuRadioGroup value={viewMode} onValueChange={handleViewModeChange}>
									<DropdownMenuRadioItem value="table" onSelect={(e) => e.preventDefault()} className="gap-2">
										<LayoutListIcon className="size-4" />
										<Trans>Table</Trans>
									</DropdownMenuRadioItem>
									<DropdownMenuRadioItem value="grid" onSelect={(e) => e.preventDefault()} className="gap-2">
										<LayoutGridIcon className="size-4" />
										<Trans>Grid</Trans>
									</DropdownMenuRadioItem>
								</DropdownMenuRadioGroup>
								{allTags.length > 0 && (
									<>
										<DropdownMenuSeparator />
										<DropdownMenuCheckboxItem
											checked={groupByTag}
											onCheckedChange={(value) => setGroupByTag(!!value)}
											onSelect={(e) => e.preventDefault()}
										>
											<Trans>Group by tag</Trans>
										</DropdownMenuCheckboxItem>
									</>
								)}
							</TableSettingsSection>
							<TableSettingsSection Icon={FilterIcon} title={<Trans>Status</Trans>}>
								<DropdownMenuRadioGroup value={statusFilter} onValueChange={handleStatusFilterChange}>
									<DropdownMenuRadioItem value="all" onSelect={(e) => e.preventDefault()}>
										<Trans>All Systems</Trans>
									</DropdownMenuRadioItem>
									<DropdownMenuRadioItem value="up" onSelect={(e) => e.preventDefault()}>
										<Trans>Up ({upSystemsLength})</Trans>
									</DropdownMenuRadioItem>
									<DropdownMenuRadioItem value="down" onSelect={(e) => e.preventDefault()}>
										<Trans>Down ({downSystemsLength})</Trans>
									</DropdownMenuRadioItem>
									<DropdownMenuRadioItem value="paused" onSelect={(e) => e.preventDefault()}>
										<Trans>Paused ({pausedSystemsLength})</Trans>
									</DropdownMenuRadioItem>
								</DropdownMenuRadioGroup>
							</TableSettingsSection>
						</TableSettingsMenu>
					</div>
				</div>
			</CardHeader>
		)
	}, [
		visibleColumns.length,
		tableSettings.sorting,
		tableSettings.columnVisibility,
		viewMode,
		locale,
		statusFilter,
		upSystemsLength,
		downSystemsLength,
		pausedSystemsLength,
		filter,
		// activeTags is a new array after every system update
		activeTagsKey,
		groupByTag,
		allTags.length,
	])

	return (
		<Card className="w-full px-3 py-5 sm:py-6 sm:px-6">
			{CardHead}
			{viewMode === "table" ? (
				// table layout
				<div className="rounded-md">
					<AllSystemsTable table={table} rows={rows} colLength={visibleColumns.length} isLoading={!systemsLoaded} />
				</div>
			) : (
				// grid layout
				<div className="grid gap-4 grid-cols-1 sm:grid-cols-2 lg:grid-cols-3">
					{rows?.length ? (
						rows.map((row) =>
							row.getIsGrouped() ? (
								<button
									type="button"
									key={row.id}
									aria-expanded={row.getIsExpanded()}
									onClick={row.getToggleExpandedHandler()}
									className="col-span-full flex items-center rounded-md px-3 py-2 -mb-1 bg-muted/30 hover:bg-muted/50 text-start"
								>
									<TagGroupLabel row={row} />
								</button>
							) : (
								<SystemCard key={row.id} row={row} table={table} colLength={visibleColumns.length} />
							)
						)
					) : (
						<div className="col-span-full text-center py-8">
							{systemsLoaded ? (
								<Trans>No systems found.</Trans>
							) : (
								<LoaderCircleIcon className="animate-spin size-10 opacity-60 mx-auto" />
							)}
						</div>
					)}
				</div>
			)}
			<DataTablePagination table={table} showSelected={false} />
		</Card>
	)
}

const AllSystemsTable = memo(
	({
		table,
		rows,
		colLength,
		isLoading,
	}: {
		table: TableType<SystemRecord>
		rows: Row<SystemRecord>[]
		colLength: number
		isLoading: boolean
	}) => {
		// based on all filtered rows rather than the current page, so every page uses the same height
		const rowHeight = table.getPrePaginationRowModel().rows.length > 10 ? 56 : 60
		return (
			<div className="max-w-full relative overflow-auto border rounded-md">
				<table className="text-sm w-full h-full">
					<SystemsTableHead table={table} />
					<TableBody onMouseEnter={preloadSystemDetail}>
						{rows.length ? (
							rows.map((row) =>
								row.getIsGrouped() ? (
									<GroupRow
										key={row.id}
										row={row}
										height={rowHeight - 12}
										className="relative safari:transform-3d border-border bg-muted/60 hover:bg-muted/80 dark:hover:bg-muted/80"
									/>
								) : (
									<SystemTableRow key={row.id} row={row} rowHeight={rowHeight} colLength={colLength} />
								)
							)
						) : (
							<TableRow>
								<TableCell colSpan={colLength} className="h-37 text-center pointer-events-none">
									{isLoading ? (
										<LoaderCircleIcon className="animate-spin size-10 opacity-60 mx-auto" />
									) : (
										<Trans>No systems found.</Trans>
									)}
								</TableCell>
							</TableRow>
						)}
					</TableBody>
				</table>
			</div>
		)
	}
)

function SystemsTableHead({ table }: { table: TableType<SystemRecord> }) {
	useLinguiContext()
	return (
		<TableHeader className="sticky top-0 z-50 w-full border-b-2">
			{table.getHeaderGroups().map((headerGroup) => (
				<tr key={headerGroup.id}>
					{headerGroup.headers.map((header) => {
						return (
							<TableHead className="px-1.5" key={header.id}>
								{flexRender(header.column.columnDef.header, header.getContext())}
							</TableHead>
						)
					})}
				</tr>
			))}
		</TableHeader>
	)
}

const SystemTableRow = memo(
	({ row, rowHeight, colLength }: { row: Row<SystemRecord>; rowHeight: number; colLength: number }) => {
		const system = row.original
		const { t } = useLingui()
		return useMemo(() => {
			return (
				<TableRow
					// data-state={row.getIsSelected() && "selected"}
					className={cn("cursor-pointer transition-opacity relative safari:transform-3d", {
						"opacity-50": system.status === SystemStatus.Paused,
					})}
				>
					{row.getVisibleCells().map((cell, i) => (
						<TableCell
							key={cell.id}
							style={{
								width: cell.column.getSize(),
								height: rowHeight,
							}}
							// in a tag group, line the system up with the tag after the group row's chevron
							className={cn("py-0 ps-4.5", i === 0 && isInGroup(row) && "ps-10.5")}
						>
							{i === 0 && isInGroup(row) && (
								// paused rows are already at half opacity, so this keeps the bar even along the group
								<TagGroupBar
									tag={String(row.getParentRow()?.groupingValue)}
									className={system.status === SystemStatus.Paused ? undefined : "opacity-50"}
								/>
							)}
							{flexRender(cell.column.columnDef.cell, cell.getContext())}
						</TableCell>
					))}
				</TableRow>
			)
		}, [system, system.status, colLength, rowHeight, t])
	}
)

const SystemCard = memo(
	({ row, table, colLength }: { row: Row<SystemRecord>; table: TableType<SystemRecord>; colLength: number }) => {
		const system = row.original
		const { t } = useLingui()

		return useMemo(() => {
			return (
				<Card
					onMouseEnter={preloadSystemDetail}
					key={system.id}
					className={cn(
						"cursor-pointer hover:shadow-md transition-all bg-transparent w-full dark:border-border duration-200 relative",
						{
							"opacity-50": system.status === SystemStatus.Paused,
						}
					)}
				>
					<CardHeader className="py-1 ps-4 pe-2 bg-muted/30 border-b border-border/60">
						<div className="flex items-center gap-1 w-full overflow-hidden">
							<h3 className="text-primary/90 min-w-0 flex-1 gap-2.5 font-semibold">
								<div className="flex items-center gap-2.5 min-w-0 flex-1">
									<IndicatorDot system={system} />
									<span className="text-[.95em]/normal tracking-normal text-primary/90 truncate">{system.name}</span>
									{/* up to half the width, so tags don't run under the buttons or hide the name */}
									<SystemTags
										tags={getUngroupedTags(row)}
										max={1}
										compact
										className="font-normal shrink-0 max-w-1/2 [&>button]:min-w-0"
									/>
								</div>
							</h3>
							{table.getColumn("actions")?.getIsVisible() && (
								<div className="flex gap-1 shrink-0 relative z-10">
									<AlertButton system={system} />
									<ActionsButton system={system} />
								</div>
							)}
						</div>
					</CardHeader>
					<CardContent className="text-sm px-5 pt-3.5 pb-4">
						<div
							className="grid gap-2.5"
							style={{ gridTemplateColumns: "24px minmax(80px, max-content) minmax(0, 1fr)" }}
						>
							{table.getAllColumns().map((column) => {
								if (
									!column.getIsVisible() ||
									column.getIsGrouped() ||
									column.id === "system" ||
									column.id === "actions"
								) {
									return null
								}
								const cell = row.getAllCells().find((cell) => cell.column.id === column.id)
								if (!cell) return null
								const Icon = column.columnDef.meta?.Icon
								return (
									<>
										<div key={`${column.id}-icon`} className="flex items-center">
											{column.id === "lastSeen" ? (
												<EyeIcon className="size-4 text-muted-foreground" />
											) : (
												Icon && <Icon className="size-4 text-muted-foreground" />
											)}
										</div>
										<div key={`${column.id}-label`} className="flex items-center text-muted-foreground pr-3">
											{getColumnLabel(column)}:
										</div>
										<div key={`${column.id}-value`} className="flex items-center min-w-0">
											{flexRender(cell.column.columnDef.cell, cell.getContext())}
										</div>
									</>
								)
							})}
						</div>
					</CardContent>
					<Link
						href={getPagePath($router, "system", { id: row.original.id })}
						className="inset-0 absolute w-full h-full"
					>
						<span className="sr-only">{row.original.name}</span>
					</Link>
				</Card>
			)
		}, [system, colLength, t])
	}
)
