import { t } from "@lingui/core/macro"
import { Trans } from "@lingui/react/macro"
import { useStore } from "@nanostores/react"
import {
	flexRender,
	getCoreRowModel,
	getFilteredRowModel,
	getPaginationRowModel,
	getSortedRowModel,
	type Row,
	type SortingState,
	type Table as TableType,
	useReactTable,
	type VisibilityState,
} from "@tanstack/react-table"
import { LoaderCircleIcon, XIcon } from "lucide-react"
import { listenKeys } from "nanostores"
import { memo, useEffect, useMemo, useRef, useState } from "react"
import { Button } from "@/components/ui/button"
import { Card, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { DataTablePagination, usePagination } from "@/components/ui/data-table-pagination"
import { Input } from "@/components/ui/input"
import { TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { pb } from "@/lib/api"
import { $allSystemsById } from "@/lib/stores"
import { useBrowserStorage } from "@/lib/utils"
import type { PveGuestRecord } from "@/types"
import { GuestSheet } from "./guest-sheet"
import { guestStatusLabel, guestTypeLabel, proxmoxGuestCols } from "./proxmox-table-columns"

const fields =
	"id,system,vmid,name,type,status,cpu,maxcpu,mem,maxmem,disk,maxdisk,netSent,netRecv,diskRead,diskWrite,uptime,tags,hastate,updated"

export default function ProxmoxTable({ systemId }: { systemId?: string }) {
	const [data, setData] = useState<PveGuestRecord[] | undefined>(undefined)
	const [sorting, setSorting] = useBrowserStorage<SortingState>(
		`sort-pve-${systemId ? 1 : 0}`,
		[{ id: systemId ? "name" : "system", desc: false }],
		sessionStorage
	)
	const [globalFilter, setGlobalFilter] = useState("")
	const { pagination, onPaginationChange, resetPageIndex } = usePagination()

	useEffect(() => {
		// The hub replaces a system's guest snapshot on every update, so each
		// fetch is authoritative for the systems it covers.
		function fetchData(forSystem?: string) {
			return pb
				.collection<PveGuestRecord>("pve_guests")
				.getFullList({
					fields,
					filter: forSystem ? pb.filter("system={:system}", { system: forSystem }) : undefined,
					requestKey: `pve-guests-${forSystem ?? "all"}`,
				})
				.then((items) => {
					setData((cur) => (forSystem ? [...(cur ?? []).filter((g) => g.system !== forSystem), ...items] : items))
				})
				.catch((e) => {
					if (!e?.isAbort) console.error(e)
				})
		}

		const initialLoad = fetchData(systemId)

		if (systemId) {
			return listenKeys($allSystemsById, [systemId], () => fetchData(systemId))
		}
		// refetch a system's guests after it updates, if Proxmox is (or was) configured
		return $allSystemsById.listen((value, oldValue, changedId) => {
			if (oldValue[changedId] && (value[changedId]?.info?.pvc || oldValue[changedId]?.info?.pvc)) {
				initialLoad.then(() => fetchData(changedId))
			}
		})
	}, [systemId])

	// hide tags column when no guest has tags
	const columnVisibility = useMemo<VisibilityState>(() => ({ tags: !!data?.some((g) => g.tags) }), [data])

	const table = useReactTable({
		data: data ?? [],
		columns: systemId ? proxmoxGuestCols.filter((col) => col.id !== "system") : proxmoxGuestCols,
		getCoreRowModel: getCoreRowModel(),
		getSortedRowModel: getSortedRowModel(),
		getFilteredRowModel: getFilteredRowModel(),
		getPaginationRowModel: getPaginationRowModel(),
		autoResetPageIndex: false,
		onPaginationChange,
		onSortingChange: (updater) => {
			setSorting(updater)
			resetPageIndex()
		},
		defaultColumn: {
			sortUndefined: "last",
			size: 100,
			minSize: 0,
		},
		state: {
			sorting,
			columnVisibility,
			globalFilter,
			pagination,
		},
		onGlobalFilterChange: (value) => {
			setGlobalFilter(value)
			resetPageIndex()
		},
		globalFilterFn: (row, _columnId, filterValue) => {
			const guest = row.original
			const systemName = $allSystemsById.get()[guest.system]?.name ?? ""
			const searchString =
				`${systemName} ${guest.vmid} ${guest.name} ${guestTypeLabel(guest.type)} ${guest.status} ${guestStatusLabel(guest.status)} ${guest.tags}`.toLowerCase()
			return (filterValue as string)
				.toLowerCase()
				.split(" ")
				.every((term) => searchString.includes(term))
		},
	})

	const rows = table.getRowModel().rows
	const visibleColumns = table.getVisibleLeafColumns()

	// without guests, only show per-system tables if Proxmox is configured
	if (systemId && !data?.length && !$allSystemsById.get()[systemId]?.info?.pvc) {
		return null
	}

	if (data?.length === 0) {
		return (
			<Card className="w-full px-3 py-5 sm:py-6 sm:px-6">
				<CardHeader className="p-0 px-2 sm:px-1">
					<CardTitle className="mb-2">
						<Trans>Proxmox Guests</Trans>
					</CardTitle>
					<CardDescription>
						<EmptyMessage systemId={systemId} />
					</CardDescription>
				</CardHeader>
			</Card>
		)
	}

	return (
		<Card className="@container w-full px-3 py-5 sm:py-6 sm:px-6">
			<CardHeader className="p-0 mb-3 sm:mb-4">
				<div className="grid md:flex gap-x-5 gap-y-3 w-full items-end">
					<div className="px-2 sm:px-1">
						<CardTitle className="mb-2">
							<Trans>Proxmox Guests</Trans>
						</CardTitle>
						<CardDescription className="flex">
							<Trans>Click on a VM or container to view more information.</Trans>
						</CardDescription>
					</div>
					<div className="relative ms-auto w-full max-w-full md:w-64">
						<Input
							placeholder={t`Filter...`}
							value={globalFilter}
							onChange={(e) => table.setGlobalFilter(e.target.value)}
							className="ps-4 pe-10 w-full"
						/>
						{globalFilter && (
							<Button
								type="button"
								variant="ghost"
								size="icon"
								aria-label={t`Clear`}
								className="absolute right-1 top-1/2 -translate-y-1/2 h-7 w-7 text-muted-foreground"
								onClick={() => table.setGlobalFilter("")}
							>
								<XIcon className="h-4 w-4" />
							</Button>
						)}
					</div>
				</div>
			</CardHeader>
			<div className="rounded-md">
				<GuestsTable table={table} rows={rows} colLength={visibleColumns.length} data={data} />
			</div>
			<DataTablePagination table={table} showSelected={false} />
		</Card>
	)
}

/** Explains why there are no guests, for one system or all systems */
function EmptyMessage({ systemId }: { systemId?: string }) {
	const allSystems = useStore($allSystemsById)
	const systems = systemId ? [allSystems[systemId]] : Object.values(allSystems)
	// info.pve is missing if the last poll failed
	const failed = systems.filter((system) => system?.info?.pvc && !system.info.pve)

	if (failed.length) {
		const names = failed.map((system) => system.name).join(", ")
		return <Trans>Unable to get Proxmox guests from {names}. Check the agent logs for details.</Trans>
	}
	return <Trans>No guests found.</Trans>
}

const GuestsTable = memo(function GuestsTable({
	table,
	rows,
	colLength,
	data,
}: {
	table: TableType<PveGuestRecord>
	rows: Row<PveGuestRecord>[]
	colLength: number
	data: PveGuestRecord[] | undefined
}) {
	const activeGuest = useRef<PveGuestRecord | null>(null)
	const [sheetOpen, setSheetOpen] = useState(false)
	const openSheet = (guest: PveGuestRecord) => {
		activeGuest.current = guest
		setSheetOpen(true)
	}

	return (
		<div className="max-w-full relative overflow-auto border rounded-md">
			<table className="text-sm w-full h-full text-nowrap">
				<TableHeader className="sticky top-0 z-50 w-full border-b-2">
					{table.getHeaderGroups().map((headerGroup) => (
						<tr key={headerGroup.id}>
							{headerGroup.headers.map((header) => (
								<TableHead className="px-2" key={header.id} style={{ width: header.getSize() }}>
									{header.isPlaceholder ? null : flexRender(header.column.columnDef.header, header.getContext())}
								</TableHead>
							))}
						</tr>
					))}
				</TableHeader>
				<TableBody>
					{rows.length ? (
						rows.map((row) => <GuestTableRow key={row.id} row={row} openSheet={openSheet} />)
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
			<GuestSheet sheetOpen={sheetOpen} setSheetOpen={setSheetOpen} activeGuest={activeGuest} />
		</div>
	)
})

const GuestTableRow = memo(function GuestTableRow({
	row,
	openSheet,
}: {
	row: Row<PveGuestRecord>
	openSheet: (guest: PveGuestRecord) => void
}) {
	return (
		<TableRow className="cursor-pointer transition-opacity" onClick={() => openSheet(row.original)}>
			{row.getVisibleCells().map((cell) => (
				<TableCell key={cell.id} className="py-0 ps-4.5" style={{ height: 54, width: cell.column.getSize() }}>
					{flexRender(cell.column.columnDef.cell, cell.getContext())}
				</TableCell>
			))}
		</TableRow>
	)
})
