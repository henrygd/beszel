import { Trans } from "@lingui/react/macro"
import { useStore } from "@nanostores/react"
import type { Row } from "@tanstack/react-table"
import { ChevronRightIcon } from "lucide-react"
import { TagBadge } from "@/components/tags/tag-badge"
import { isInGroup } from "@/components/ui/table-grouping"
import { SystemStatus } from "@/lib/enums"
import { $userSettings } from "@/lib/stores"
import { shownTagColor, tagKey, tagSwatchClass, UNTAGGED } from "@/lib/tags"
import { cn } from "@/lib/utils"
import type { SystemRecord } from "@/types"

/** Tags to show on a system, without the tag of the group it's listed in, which the group row shows */
export function getUngroupedTags(row: Row<SystemRecord>) {
	const tags = row.original.tags ?? undefined
	if (!isInGroup(row)) {
		return tags
	}
	const group = tagKey(String(row.getParentRow()?.groupingValue))
	return tags?.filter((tag) => tagKey(tag) !== group)
}

/**
 * Bar in the tag's color along the start edge of a table row, which joins the rows of a group.
 * The row must be positioned.
 */
export function TagGroupBar({ tag, className }: { tag: string; className?: string }) {
	const { tagColors } = useStore($userSettings, { keys: ["tagColors"] })
	return (
		<span
			aria-hidden="true"
			className={cn(
				"absolute start-0 inset-y-0 w-[3px] pointer-events-none",
				tag === UNTAGGED ? "bg-muted-foreground/50" : tagSwatchClass(shownTagColor(tag, tagColors)),
				className
			)}
		/>
	)
}

/** Label of a tag group in the systems table: expand chevron, tag, system count and status summary */
export function TagGroupLabel({ row, className }: { row: Row<SystemRecord>; className?: string }) {
	const tag = String(row.groupingValue)
	const systems = row.getLeafRows()
	let up = 0
	let down = 0
	let paused = 0
	for (const { original } of systems) {
		if (original.status === SystemStatus.Up) up++
		else if (original.status === SystemStatus.Down) down++
		else if (original.status === SystemStatus.Paused) paused++
	}
	return (
		// the system column sizes to its content, so keep the counts on one line when groups are collapsed
		<div className={cn("flex items-center gap-2 min-w-0 text-sm whitespace-nowrap", className)}>
			<ChevronRightIcon
				className={cn("size-4 shrink-0 text-muted-foreground transition-transform", row.getIsExpanded() && "rotate-90")}
				aria-hidden="true"
			/>
			{tag === UNTAGGED ? (
				<span className="font-medium text-muted-foreground">
					<Trans>No tags</Trans>
				</span>
			) : (
				<TagBadge tag={tag} />
			)}
			<span className="text-muted-foreground tabular-nums">({systems.length})</span>
			<span className="flex items-center gap-2.5 ms-1 text-xs text-muted-foreground tabular-nums">
				{up > 0 && (
					<span className="flex items-center gap-1">
						<span className="size-2 rounded-full bg-green-500" />
						<Trans>{up} up</Trans>
					</span>
				)}
				{down > 0 && (
					<span className="flex items-center gap-1">
						<span className="size-2 rounded-full bg-red-500" />
						<Trans>{down} down</Trans>
					</span>
				)}
				{paused > 0 && (
					<span className="flex items-center gap-1">
						<span className="size-2 rounded-full bg-primary/40" />
						<Trans>{paused} paused</Trans>
					</span>
				)}
			</span>
		</div>
	)
}
