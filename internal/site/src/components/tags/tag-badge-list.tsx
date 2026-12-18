import { TagBadge } from "@/components/tags/tag-badge"
import { Badge } from "@/components/ui/badge"
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip"
import { cn } from "@/lib/utils"
import type { TagRecord } from "@/types"

/** Shows up to `max` tags, then a "+N" badge with a tooltip listing the rest. Has no wrapping element. */
export function TagBadgeList({
	tags,
	max,
	badgeClassName,
}: {
	tags: TagRecord[]
	max: number
	badgeClassName?: string
}) {
	return (
		<>
			{tags.slice(0, max).map((tag) => (
				<TagBadge key={tag.id} tag={tag} className={badgeClassName} />
			))}
			{tags.length > max && (
				<Tooltip>
					<TooltipTrigger asChild>
						<Badge variant="secondary" className={cn("cursor-default", badgeClassName)}>
							+{tags.length - max}
						</Badge>
					</TooltipTrigger>
					<TooltipContent>
						<div className="flex flex-wrap gap-1 max-w-64">
							{tags.slice(max).map((tag) => (
								<TagBadge key={tag.id} tag={tag} />
							))}
						</div>
					</TooltipContent>
				</Tooltip>
			)}
		</>
	)
}
