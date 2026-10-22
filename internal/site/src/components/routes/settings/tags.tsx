import { plural } from "@lingui/core/macro"
import { Trans, useLingui } from "@lingui/react/macro"
import { useStore } from "@nanostores/react"
import {
	type ColumnDef,
	flexRender,
	getCoreRowModel,
	getFilteredRowModel,
	getPaginationRowModel,
	getSortedRowModel,
	type RowSelectionState,
	type SortingState,
	useReactTable,
} from "@tanstack/react-table"
import { PlusIcon, ServerIcon, TagIcon, Trash2Icon } from "lucide-react"
import { useMemo, useState } from "react"
import { TagBadge } from "@/components/tags/tag-badge"
import { TagEditDialog } from "@/components/tags/tag-edit-dialog"
import {
	AlertDialog,
	AlertDialogAction,
	AlertDialogCancel,
	AlertDialogContent,
	AlertDialogDescription,
	AlertDialogFooter,
	AlertDialogHeader,
	AlertDialogTitle,
	AlertDialogTrigger,
} from "@/components/ui/alert-dialog"
import { Button, buttonVariants } from "@/components/ui/button"
import { Checkbox } from "@/components/ui/checkbox"
import { DataTablePagination, usePagination } from "@/components/ui/data-table-pagination"
import {
	SelectFilteredRowsCheckbox,
	SelectionToolbar,
	selectionDeleteClassName,
} from "@/components/ui/data-table-selection"
import { sortableHeader, TableFilterInput } from "@/components/ui/data-table-settings"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { toast } from "@/components/ui/use-toast"
import { sendInBatches } from "@/lib/api"
import { $systems, $tags } from "@/lib/stores"
import { groupSystemsByTag } from "@/lib/tag-utils"
import { matchesTableFilter } from "@/lib/utils"
import type { SystemRecord, TagRecord } from "@/types"

type TagRow = { tag: TagRecord; systems: SystemRecord[] }

export default function TagsSettings() {
	const { t } = useLingui()
	const tags = useStore($tags)
	const systems = useStore($systems)
	// tag being edited, null for a new tag, undefined while the dialog is closed
	const [editing, setEditing] = useState<TagRecord | null>()
	const [globalFilter, setGlobalFilter] = useState("")
	const [sorting, setSorting] = useState<SortingState>([])
	const [rowSelection, setRowSelection] = useState<RowSelectionState>({})
	const { pagination, onPaginationChange, resetPageIndex } = usePagination()

	const data = useMemo((): TagRow[] => {
		const systemsByTag = groupSystemsByTag([...systems].sort((a, b) => a.name.localeCompare(b.name)))
		return tags.map((tag) => ({ tag, systems: systemsByTag[tag.id] ?? [] }))
	}, [tags, systems])

	const columns = useMemo(
		(): ColumnDef<TagRow>[] => [
			{
				id: "select",
				header: ({ table }) => <SelectFilteredRowsCheckbox table={table} />,
				cell: ({ row }) => (
					<Checkbox
						className="ms-2"
						checked={row.getIsSelected()}
						onCheckedChange={(value) => row.toggleSelected(!!value)}
						onClick={(e) => e.stopPropagation()}
						aria-label={t`Select row`}
					/>
				),
				enableSorting: false,
			},
			{
				id: "name",
				accessorFn: ({ tag }) => tag.name,
				meta: { label: () => t`Tag`, Icon: TagIcon },
				header: sortableHeader,
				cell: ({ row }) => <TagBadge tag={row.original.tag} />,
			},
			{
				id: "systems",
				accessorFn: ({ systems }) => systems.length,
				meta: { label: () => t`Systems`, Icon: ServerIcon },
				header: sortableHeader,
				// a button so the row's edit dialog can be opened with the keyboard
				cell: ({ row: { original } }) => (
					<Button variant="ghost" size="sm" className="gap-2" aria-label={t`Edit ${original.tag.name}`}>
						{original.systems.length}
						{original.systems.length > 0 && (
							<span className="text-muted-foreground text-xs truncate max-w-40 hidden sm:inline">
								({original.systems.map((system) => system.name).join(", ")})
							</span>
						)}
					</Button>
				),
			},
		],
		[t]
	)

	const table = useReactTable({
		data,
		columns,
		// Key selection by record id so realtime changes don't shift it onto other rows.
		getRowId: ({ tag }) => tag.id,
		getCoreRowModel: getCoreRowModel(),
		getPaginationRowModel: getPaginationRowModel(),
		getSortedRowModel: getSortedRowModel(),
		getFilteredRowModel: getFilteredRowModel(),
		onSortingChange: (updater) => {
			setSorting(updater)
			resetPageIndex()
		},
		onGlobalFilterChange: (value) => {
			setGlobalFilter(value)
			resetPageIndex()
		},
		autoResetPageIndex: false,
		onRowSelectionChange: setRowSelection,
		onPaginationChange,
		state: { sorting, globalFilter, rowSelection, pagination },
		globalFilterFn: ({ original }, _columnId, filterValue) =>
			matchesTableFilter(filterValue, original.tag.name, ...original.systems.map((system) => system.name)),
	})

	const rows = table.getRowModel().rows
	// leaves out selected rows hidden by the filter, so they are never deleted unseen
	const selectedRows = table.getFilteredSelectedRowModel().rows

	async function handleDelete() {
		try {
			await sendInBatches(selectedRows, (batch, { id }) => batch.collection("tags").delete(id))
			table.resetRowSelection()
			toast({ title: plural(selectedRows.length, { one: "Tag deleted", other: "Tags deleted" }) })
		} catch (e) {
			console.error("Failed to delete tag(s)", e)
			toast({ title: t`Error`, description: t`Failed to delete tag(s).`, variant: "destructive" })
		}
	}

	return (
		<div className="@container w-full">
			<div className="@3xl:flex items-end mb-4 gap-4">
				<div>
					<h3 className="text-xl font-medium mb-2">
						<Trans>Tags</Trans>
					</h3>
					<p className="text-sm text-muted-foreground leading-relaxed">
						<Trans>Create and manage tags to organize your systems.</Trans>
					</p>
				</div>
				<div className="flex items-center gap-2 ms-auto mt-3 @3xl:mt-0">
					{selectedRows.length > 0 && (
						<SelectionToolbar count={selectedRows.length} onClear={() => table.resetRowSelection()}>
							<AlertDialog>
								<AlertDialogTrigger asChild>
									<Button variant="outline" className={selectionDeleteClassName}>
										<Trash2Icon className="size-4" />
										<span className="ms-1.5">
											<Trans>Delete</Trans>
										</span>
									</Button>
								</AlertDialogTrigger>
								<AlertDialogContent>
									<AlertDialogHeader>
										<AlertDialogTitle>
											<Trans>Are you sure?</Trans>
										</AlertDialogTitle>
										<AlertDialogDescription>
											<Trans>
												This will permanently delete {selectedRows.length} tag(s) and remove them from all systems.
											</Trans>
										</AlertDialogDescription>
									</AlertDialogHeader>
									<AlertDialogFooter>
										<AlertDialogCancel>
											<Trans>Cancel</Trans>
										</AlertDialogCancel>
										<AlertDialogAction className={buttonVariants({ variant: "destructive" })} onClick={handleDelete}>
											<Trans>Delete</Trans>
										</AlertDialogAction>
									</AlertDialogFooter>
								</AlertDialogContent>
							</AlertDialog>
						</SelectionToolbar>
					)}
					<TableFilterInput
						value={globalFilter}
						onChange={table.setGlobalFilter}
						className="@3xl:flex-none @3xl:w-48"
					/>
					<Button onClick={() => setEditing(null)} className="shrink-0">
						<PlusIcon className="size-4 sm:me-2" />
						<span className="max-sm:sr-only">
							<Trans>Create Tag</Trans>
						</span>
					</Button>
				</div>
			</div>

			<TagEditDialog tag={editing} onClose={() => setEditing(undefined)} />

			<div className="rounded-md border overflow-x-auto whitespace-nowrap">
				<Table>
					<TableHeader>
						{table.getHeaderGroups().map((headerGroup) => (
							<tr key={headerGroup.id} className="border-border/50">
								{headerGroup.headers.map((header) => (
									<TableHead className="px-2" key={header.id}>
										{flexRender(header.column.columnDef.header, header.getContext())}
									</TableHead>
								))}
							</tr>
						))}
					</TableHeader>
					<TableBody>
						{rows.map((row) => (
							<TableRow
								key={row.id}
								data-state={row.getIsSelected() && "selected"}
								className="cursor-pointer"
								onClick={() => setEditing(row.original.tag)}
							>
								{row.getVisibleCells().map((cell) => (
									<TableCell key={cell.id} className="py-2">
										{flexRender(cell.column.columnDef.cell, cell.getContext())}
									</TableCell>
								))}
							</TableRow>
						))}
						{!rows.length && (
							<TableRow>
								<TableCell colSpan={columns.length} className="h-24 text-center text-muted-foreground">
									{tags.length ? <Trans>No results.</Trans> : <Trans>No tags created yet.</Trans>}
								</TableCell>
							</TableRow>
						)}
					</TableBody>
				</Table>
			</div>
			<DataTablePagination table={table} />
		</div>
	)
}
