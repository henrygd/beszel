import { Badge, type BadgeProps } from "@/components/ui/badge"
import { getTagColorClasses } from "@/lib/tag-utils"
import { cn } from "@/lib/utils"
import type { TagRecord } from "@/types"

/** Tag name in its color. Ignores pointer events so clicks reach the row or link behind it. */
export function TagBadge({
	tag,
	className,
	children,
	...props
}: BadgeProps & { tag: Pick<TagRecord, "name" | "color"> }) {
	return (
		<Badge className={cn("pointer-events-none", getTagColorClasses(tag.color), className)} {...props}>
			{tag.name}
			{children}
		</Badge>
	)
}
