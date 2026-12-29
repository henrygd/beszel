import { t } from "@lingui/core/macro"
import { Trans } from "@lingui/react/macro"
import type { Table } from "@tanstack/react-table"
import { XIcon } from "lucide-react"
import { type ReactNode, useEffect } from "react"
import { Button } from "@/components/ui/button"
import { Checkbox } from "@/components/ui/checkbox"

/**
 * Header checkbox that toggles every row matching the current filter, across all pages.
 * Rows hidden by the filter are left untouched so bulk actions never hit them.
 */
export function SelectFilteredRowsCheckbox<TData>({ table }: { table: Table<TData> }) {
	const filteredRows = table.getFilteredRowModel().rows
	const selectedCount = filteredRows.filter((row) => row.getIsSelected()).length
	const allSelected = filteredRows.length > 0 && selectedCount === filteredRows.length
	return (
		<Checkbox
			className="ms-2"
			checked={allSelected || (selectedCount > 0 && "indeterminate")}
			onClick={(event) => event.stopPropagation()}
			onCheckedChange={(value) =>
				table.setRowSelection((prev) => {
					const next = { ...prev }
					for (const row of filteredRows) {
						if (value) {
							next[row.id] = true
						} else {
							delete next[row.id]
						}
					}
					return next
				})
			}
			aria-label={t`Select all`}
		/>
	)
}

/** Red outline for a toolbar Delete button. Solid red is kept for the confirm dialog. */
export const selectionDeleteClassName =
	"border-destructive/40 text-destructive hover:bg-destructive/10 hover:text-destructive dark:text-red-400 dark:hover:bg-destructive/15 dark:hover:text-red-400"

/** Bulk action bar shown while rows are selected. Fixed to the bottom on small screens. */
export function SelectionToolbar(props: { count: number; onClear: () => void; children: ReactNode }) {
	const { onClear, children } = props
	// Pad the page while the bar is fixed to the bottom, so it never covers the last content (pagination).
	useEffect(() => {
		document.body.classList.add("max-md-lg:pb-18")
		return () => document.body.classList.remove("max-md-lg:pb-18")
	}, [])
	return (
		<div className="fixed bottom-0 left-0 z-50 flex w-full items-center gap-2 border-t bg-background/80 p-4 shadow-[0_-4px_12px_rgb(0_0_0/0.06)] backdrop-blur-md md-lg:static md-lg:w-auto md-lg:border-0 md-lg:bg-transparent md-lg:p-0 md-lg:shadow-none md-lg:backdrop-blur-none">
			<Button variant="ghost" size="icon" aria-label={t`Clear`} title={t`Clear`} onClick={onClear}>
				<XIcon className="size-4" />
			</Button>
			<span className="me-auto whitespace-nowrap text-sm tabular-nums text-muted-foreground md-lg:me-1">
				{/* props.count, not a variable, to share the "{0} selected" message */}
				<Trans>{props.count} selected</Trans>
			</span>
			{children}
		</div>
	)
}
