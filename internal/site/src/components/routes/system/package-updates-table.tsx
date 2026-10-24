import { t } from "@lingui/core/macro"
import { Trans } from "@lingui/react/macro"
import {
	type Column,
	type ColumnDef,
	flexRender,
	getCoreRowModel,
	getFilteredRowModel,
	getPaginationRowModel,
	getSortedRowModel,
	type SortingState,
	useReactTable,
} from "@tanstack/react-table"
import {
	ArrowUpDownIcon,
	ClockIcon,
	GitCompareArrowsIcon,
	PackageCheckIcon,
	PackageIcon,
	PackageOpenIcon,
	ShieldAlertIcon,
	XIcon,
} from "lucide-react"
import { useEffect, useMemo, useState } from "react"
import { Badge, type BadgeProps } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Card, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { DataTablePagination, usePagination } from "@/components/ui/data-table-pagination"
import { Input } from "@/components/ui/input"
import { Separator } from "@/components/ui/separator"
import { TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip"
import { pb } from "@/lib/api"
import { classifyVersionChange, type VersionChange } from "@/lib/package-updates"
import { cn, formatShortDate } from "@/lib/utils"
import type { PackageUpdate, PackageUpdates } from "@/types"

interface PackageUpdateRow extends PackageUpdate {
	change: VersionChange
}

/** Sort order of version changes, so ascending puts major first. */
const changeRank: Record<VersionChange, number> = { major: 0, minor: 1, patch: 2, revision: 3, other: 4 }

const changeVariant: Record<VersionChange, BadgeProps["variant"]> = {
	major: "danger",
	minor: "warning",
	patch: "success",
	revision: "secondary",
	other: "outline",
}

function changeLabel(change: VersionChange) {
	switch (change) {
		case "major":
			return t({ message: "Major", comment: "Package version" })
		case "minor":
			return t({ message: "Minor", comment: "Package version" })
		case "patch":
			return t({ message: "Patch", comment: "Package version" })
		case "revision":
			return t({ message: "Revision", comment: "Package version" })
		default:
			return t({ message: "Other", comment: "Package version" })
	}
}

function HeaderButton({
	column,
	name,
	Icon,
}: {
	column: Column<PackageUpdateRow>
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
			<Icon className="size-4" />
			{name}
			<ArrowUpDownIcon className="size-4" />
		</Button>
	)
}

function getColumns(securityKnown: boolean): ColumnDef<PackageUpdateRow>[] {
	const columns: ColumnDef<PackageUpdateRow>[] = [
		{
			id: "name",
			accessorFn: (pkg) => pkg.name,
			sortingFn: (a, b) => a.original.name.localeCompare(b.original.name),
			header: ({ column }) => (
				<HeaderButton
					column={column}
					name={t({ message: "Package", comment: "Software package" })}
					Icon={PackageIcon}
				/>
			),
			cell: ({ row }) =>
				row.original.phased ? (
					<span className="ms-1.5 flex items-center gap-2">
						{row.original.name}
						<Tooltip>
							<TooltipTrigger asChild>
								<ClockIcon
									className="size-3.5 shrink-0 text-muted-foreground"
									aria-label={t({ message: "Held back", comment: "Package update held back by a phased rollout" })}
								/>
							</TooltipTrigger>
							<TooltipContent>
								<Trans>Held back by a phased rollout.</Trans>
							</TooltipContent>
						</Tooltip>
					</span>
				) : (
					<span className="ms-1.5 block">{row.original.name}</span>
				),
		},
		{
			id: "current",
			accessorFn: (pkg) => pkg.current ?? "",
			enableSorting: false,
			header: () => (
				<span className="flex items-center gap-2 px-3">
					<PackageCheckIcon className="size-4" />
					<Trans comment="Current package version">Current</Trans>
				</span>
			),
			cell: ({ getValue }) => (
				<span className="ms-1.5 block font-mono text-sm text-muted-foreground">{(getValue() as string) || "-"}</span>
			),
		},
		{
			id: "available",
			accessorFn: (pkg) => pkg.available,
			enableSorting: false,
			header: () => (
				<span className="flex items-center gap-2 px-3">
					<PackageOpenIcon className="size-4" />
					<Trans comment="Package version available to install">Available</Trans>
				</span>
			),
			cell: ({ getValue }) => <span className="ms-1.5 block font-mono text-sm">{getValue() as string}</span>,
		},
	]
	if (securityKnown) {
		columns.push({
			id: "security",
			accessorFn: (pkg) => (pkg.security ? 1 : 0),
			header: ({ column }) => (
				<HeaderButton
					column={column}
					name={t({ message: "Security", comment: "Security update" })}
					Icon={ShieldAlertIcon}
				/>
			),
			cell: ({ row }) =>
				row.original.security ? (
					<span className="ms-1.5 flex items-center gap-1.5 text-red-600 dark:text-red-400">
						<ShieldAlertIcon className="size-4" />
						<Trans>Security</Trans>
					</span>
				) : null,
		})
	}
	// Change is always the last column, pinned to the right edge of the table
	columns.push({
		id: "change",
		accessorFn: (pkg) => changeRank[pkg.change],
		header: ({ column }) => (
			<HeaderButton
				column={column}
				name={t({ message: `Change`, comment: "Version change" })}
				Icon={GitCompareArrowsIcon}
			/>
		),
		cell: ({ row }) => (
			<Badge variant={changeVariant[row.original.change]} className="ms-1.5">
				{changeLabel(row.original.change)}
			</Badge>
		),
	})
	return columns
}

/**
 * Lists pending package updates reported by the agent. The agent caches the result of
 * its background check, so this refetches when the counts change or the system reconnects.
 */
export default function PackageUpdatesTable({
	systemId,
	counts,
	rebootRequired,
	isOnline,
}: {
	systemId: string
	counts: string
	rebootRequired: boolean
	isOnline: boolean
}) {
	// The last result stays on screen while new counts are fetched, so the card does
	// not disappear on every check or reconnect. It is dropped when the system changes.
	const [result, setResult] = useState<{
		systemId: string
		data?: PackageUpdates
		error?: string
	} | null>(null)
	const currentResult = result?.systemId === systemId ? result : null
	const data = currentResult?.data
	const error = currentResult?.error
	const [sorting, setSorting] = useState<SortingState>([{ id: "name", desc: false }])
	const [globalFilter, setGlobalFilter] = useState("")
	const { pagination, onPaginationChange, resetPageIndex } = usePagination()

	useEffect(() => {
		if (!isOnline) return
		let cancelled = false
		pb.send<PackageUpdates>("/api/beszel/package-updates", { query: { system: systemId } })
			.then((result) => {
				if (cancelled) return
				setResult({ systemId, data: result })
			})
			.catch((err) => {
				if (cancelled) return
				setResult({ systemId, error: err?.message || t`Failed to load package updates` })
			})
		return () => {
			cancelled = true
		}
	}, [systemId, counts, isOnline])

	const rows = useMemo<PackageUpdateRow[]>(
		() => (data?.packages ?? []).map((pkg) => ({ ...pkg, change: classifyVersionChange(pkg.current, pkg.available) })),
		[data]
	)
	// While offline the list is not fetched, so the summary uses the counts
	// [installable, security?, phased?] from the system record.
	const cachedCounts = counts.split(",").map(Number)
	const securityKnown = isOnline ? !!data?.securityKnown : cachedCounts.length > 1 && cachedCounts[1] >= 0
	const phasedCount = isOnline ? rows.filter((pkg) => pkg.phased).length : (cachedCounts[2] ?? 0)
	const columns = useMemo(() => getColumns(securityKnown), [securityKnown])

	const table = useReactTable({
		data: rows,
		columns,
		getCoreRowModel: getCoreRowModel(),
		getSortedRowModel: getSortedRowModel(),
		getFilteredRowModel: getFilteredRowModel(),
		getPaginationRowModel: getPaginationRowModel(),
		onSortingChange: (updater) => {
			setSorting(updater)
			resetPageIndex()
		},
		onGlobalFilterChange: (value) => {
			setGlobalFilter(value)
			resetPageIndex()
		},
		autoResetPageIndex: false,
		onPaginationChange,
		state: { sorting, globalFilter, pagination },
		globalFilterFn: (row, _columnId, filterValue: string) => {
			const pkg = row.original
			const searchString = `${pkg.name} ${pkg.current ?? ""} ${pkg.available} ${changeLabel(pkg.change)}`.toLowerCase()
			return filterValue
				.toLowerCase()
				.split(" ")
				.every((term) => searchString.includes(term))
		},
	})

	if (isOnline && !data && !error) {
		return null
	}

	const securityCount = isOnline ? rows.filter((pkg) => pkg.security).length : cachedCounts[1]
	// offline the last list may be stale, so only the message row is shown
	const tableRows = isOnline && !error ? table.getRowModel().rows : []

	return (
		<Card className="@container w-full px-3 py-5 sm:py-6 sm:px-6">
			<CardHeader className="p-0 mb-3 sm:mb-4">
				<div className="grid md:flex gap-x-5 gap-y-3 w-full items-end">
					<div className="px-2 sm:px-1">
						<CardTitle className="mb-2">
							<Trans>Package Updates</Trans>
						</CardTitle>
						<CardDescription className="flex items-center flex-wrap">
							{isOnline && data?.manager && (
								<>
									<span className="font-mono">{data.manager}</span>
									<Separator orientation="vertical" className="h-4 mx-2 bg-primary/40" />
								</>
							)}
							<Trans>Total: {isOnline ? rows.length : cachedCounts[0] + phasedCount}</Trans>
							{phasedCount > 0 && (
								<>
									<Separator orientation="vertical" className="h-4 mx-2 bg-primary/40" />
									<Trans comment="Package updates held back by a phased rollout">Phased: {phasedCount}</Trans>
								</>
							)}
							{securityKnown && (
								<>
									<Separator orientation="vertical" className="h-4 mx-2 bg-primary/40" />
									<Trans>Security: {securityCount}</Trans>
								</>
							)}
							{rebootRequired && (
								<>
									<Separator orientation="vertical" className="h-4 mx-2 bg-primary/40" />
									<Trans>Reboot required</Trans>
								</>
							)}
							{isOnline && !!data?.checkedAt && (
								<>
									<Separator orientation="vertical" className="h-4 mx-2 bg-primary/40" />
									<Trans>Checked {formatShortDate(new Date(data.checkedAt * 1000).toISOString())}</Trans>
								</>
							)}
						</CardDescription>
					</div>
					{isOnline && rows.length > 0 && (
						<div className="relative ms-auto w-full max-w-full md:w-64">
							<Input
								placeholder={t`Filter...`}
								value={globalFilter}
								onChange={(event) => table.setGlobalFilter(event.target.value)}
								className="px-4 w-full max-w-full md:w-64"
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
					)}
				</div>
			</CardHeader>
			<div className="max-w-full relative overflow-x-auto border rounded-md">
				<table className="text-sm w-full text-nowrap">
					<TableHeader className="sticky top-0 z-50 w-full border-b-2">
						{table.getHeaderGroups().map((headerGroup) => (
							<tr key={headerGroup.id}>
								{headerGroup.headers.map((header) => (
									<TableHead className={cn("px-2", header.column.id === "change" && "w-0")} key={header.id}>
										{header.isPlaceholder ? null : flexRender(header.column.columnDef.header, header.getContext())}
									</TableHead>
								))}
							</tr>
						))}
					</TableHeader>
					<TableBody>
						{tableRows.length ? (
							tableRows.map((row) => (
								<TableRow key={row.id} className={cn(row.original.phased && "text-muted-foreground")}>
									{row.getVisibleCells().map((cell) => (
										<TableCell key={cell.id} className="py-2.5">
											{flexRender(cell.column.columnDef.cell, cell.getContext())}
										</TableCell>
									))}
								</TableRow>
							))
						) : (
							<TableRow>
								<TableCell
									colSpan={columns.length}
									className="h-37 text-center whitespace-normal text-muted-foreground pointer-events-none"
								>
									{!isOnline ? (
										<Trans>Package details will be refreshed when the system is back online.</Trans>
									) : error ? (
										error
									) : rows.length ? (
										<Trans>No results.</Trans>
									) : rebootRequired ? (
										<Trans>Up to date. Reboot to finish applying the installed updates.</Trans>
									) : (
										<Trans>Up to date</Trans>
									)}
								</TableCell>
							</TableRow>
						)}
					</TableBody>
				</table>
			</div>
			{isOnline && !error && <DataTablePagination table={table} showSelected={false} />}
		</Card>
	)
}
