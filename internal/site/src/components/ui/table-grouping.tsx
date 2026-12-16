import { flexRender, type Row } from "@tanstack/react-table"
import { ChevronRightIcon } from "lucide-react"
import type { ReactNode } from "react"
import { TableCell, TableRow } from "@/components/ui/table"
import { cn } from "@/lib/utils"

// Prefix of the grouping value given to rows without a group of their own
const SOLO = "\0"

/**
 * Grouping value for a column whose rows may have no group. Each such row gets a group of its
 * own, which `mapGroupedRows` draws as the plain row, instead of all of them forming one group.
 */
export function soloGroupingValue(value: string | null | undefined, id: string) {
	return value || `${SOLO}${id}`
}

/** Whether a grouped row holds a single row that has no group */
export function isSoloGroup<T>(row: Row<T>) {
	return row.getIsGrouped() && String(row.groupingValue).startsWith(SOLO)
}

/** Whether a row sits inside a real group, so it can be indented under the group row */
export function isInGroup<T>(row: Row<T>) {
	// group row ids are `${columnId}:${groupingValue}`
	return row.depth > 0 && !row.parentId?.includes(`:${SOLO}`)
}

/** The single container under a solo group, which further grouping levels can nest deeper */
function onlyRow<T>(row: Row<T>): Row<T> {
	let current = row
	while (current.getIsGrouped() && current.subRows.length > 0) {
		current = current.subRows[0]
	}
	return current
}

/** Draws grouped rows: plain rows as they are, solo groups as their single row, groups as `GroupRow` */
export function mapGroupedRows<T>(
	rows: Row<T>[],
	renderRow: (row: Row<T>) => ReactNode,
	renderGroup: (row: Row<T>) => ReactNode = (row) => <GroupRow key={row.id} row={row} />
) {
	return rows.map((row) => {
		if (!row.getIsGrouped()) {
			return renderRow(row)
		}
		if (isSoloGroup(row)) {
			return renderRow(onlyRow(row))
		}
		return renderGroup(row)
	})
}

/**
 * Row of a group that expands on click. Each cell draws its column's `aggregatedCell`, or its
 * normal cell when the column only sets an `aggregationFn`. Not memoized: it has to redraw when
 * the row is expanded or collapsed.
 */
export function GroupRow<T>({
	row,
	cellClassName = "py-0 ps-4.5",
	height = 54,
}: {
	row: Row<T>
	cellClassName?: string
	height?: number
}) {
	return (
		<TableRow
			className="cursor-pointer bg-muted/30"
			aria-expanded={row.getIsExpanded()}
			onClick={row.getToggleExpandedHandler()}
		>
			{row.getVisibleCells().map((cell) => {
				const { aggregatedCell, aggregationFn, cell: leafCell } = cell.column.columnDef
				const content = aggregatedCell ?? (aggregationFn ? leafCell : null)
				return (
					<TableCell
						key={cell.id}
						className={cn(cellClassName, row.depth > 0 && "ps-9")}
						style={{ height, width: cell.column.getSize() }}
					>
						{content ? flexRender(content, cell.getContext()) : null}
					</TableCell>
				)
			})}
		</TableRow>
	)
}

/** Group name cell with an expand chevron and the number of rows in the group, for an `aggregatedCell` */
export function GroupNameCell<T>({ row, label, className }: { row: Row<T>; label: ReactNode; className?: string }) {
	return (
		<div className={cn("flex items-center gap-1.5", className)}>
			<ChevronRightIcon
				className={cn("size-4 shrink-0 transition-transform", row.getIsExpanded() && "rotate-90")}
				aria-hidden="true"
			/>
			<span className="truncate font-medium">{label}</span>
			{/* leaf rows include the rows of nested groups, so only the containers are counted */}
			<span className="text-muted-foreground tabular-nums">
				({row.getLeafRows().filter((leaf) => !leaf.getIsGrouped()).length})
			</span>
		</div>
	)
}
