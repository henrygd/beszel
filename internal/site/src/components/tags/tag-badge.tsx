import { useLingui } from "@lingui/react/macro"
import { useStore } from "@nanostores/react"
import { getPagePath } from "@nanostores/router"
import type { ReactNode } from "react"
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip"
import { $userSettings } from "@/lib/stores"
import {
	$tagFilter,
	pickedTagColor,
	setTagFilter,
	type TagColor,
	tagColorClass,
	tagKey,
	toggleTagFilter,
} from "@/lib/tags"
import { cn } from "@/lib/utils"
import { $router, navigate } from "../router"

const badgeClass =
	"inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-xs font-medium leading-4 whitespace-nowrap"

/** Badge classes for a tag, in the color the user picked for it or its automatic color */
function useTagColorClass(tag: string) {
	const { tagColors } = useStore($userSettings, { keys: ["tagColors"] })
	return tagColorClass(tag, pickedTagColor(tag, tagColors))
}

/** A tag in its color */
export function TagBadge({
	tag,
	color,
	className,
	children,
}: {
	tag: string
	/** Show this color instead of the saved one, or the automatic color if null */
	color?: TagColor | null
	className?: string
	children?: ReactNode
}) {
	const savedClass = useTagColorClass(tag)
	return (
		<span className={cn(badgeClass, color === undefined ? savedClass : tagColorClass(tag, color), className)}>
			<span className="truncate max-w-40">{tag}</span>
			{children}
		</span>
	)
}

/**
 * A tag that filters the systems table when clicked. With `navigateHome`, it shows only
 * systems with the tag on the dashboard; otherwise it toggles the tag in the current filter.
 */
export function TagFilterButton({
	tag,
	navigateHome,
	compact,
	className,
}: {
	tag: string
	navigateHome?: boolean
	/** Truncate the tag sooner, for tight spaces */
	compact?: boolean
	className?: string
}) {
	const { t } = useLingui()
	const colorClass = useTagColorClass(tag)
	const active = useStore($tagFilter).some((t) => tagKey(t) === tagKey(tag))
	return (
		<button
			type="button"
			title={navigateHome || !active ? t`Show systems tagged ${tag}` : t`Stop filtering by ${tag}`}
			className={cn(
				badgeClass,
				colorClass,
				"relative z-10 cursor-pointer hover:brightness-110 hover:ring-1 ring-current/30 focus-visible:outline-hidden focus-visible:ring-2",
				!navigateHome && active && "ring-1",
				className
			)}
			onClick={(e) => {
				// keep the row or card link behind the badge from opening the system
				e.preventDefault()
				e.stopPropagation()
				if (navigateHome) {
					setTagFilter([tag])
					navigate(getPagePath($router, "home"))
				} else {
					toggleTagFilter(tag)
				}
			}}
		>
			<span className={cn("truncate", compact ? "max-w-24" : "max-w-40")}>{tag}</span>
		</button>
	)
}

/**
 * A system's tags as filter buttons. Shows up to `max`, then a "+N" badge listing the rest.
 * With `compact`, tags are narrower, and below the lg breakpoint only the first one is shown.
 */
export function SystemTags({
	tags,
	max = Number.POSITIVE_INFINITY,
	navigateHome,
	compact,
	className,
}: {
	tags?: string[]
	max?: number
	navigateHome?: boolean
	compact?: boolean
	className?: string
}) {
	if (!tags?.length) {
		return null
	}
	const hidden = tags.length - max
	// tags that are hidden at some screen size
	const collapsed = tags.slice(compact ? 1 : max)
	return (
		<span className={cn("flex items-center gap-1 min-w-0", className)}>
			{tags.slice(0, max).map((tag, i) => (
				<TagFilterButton
					key={tag}
					tag={tag}
					navigateHome={navigateHome}
					compact={compact}
					className={cn(compact && i > 0 && "max-lg:hidden")}
				/>
			))}
			{collapsed.length > 0 && (
				<Tooltip>
					<TooltipTrigger asChild>
						<span
							className={cn(
								badgeClass,
								"relative z-10 shrink-0 bg-muted text-muted-foreground cursor-default",
								hidden <= 0 && "lg:hidden"
							)}
						>
							{compact && <span className="lg:hidden">+{collapsed.length}</span>}
							{hidden > 0 && <span className={cn(compact && "max-lg:hidden")}>+{hidden}</span>}
						</span>
					</TooltipTrigger>
					<TooltipContent className="flex flex-wrap gap-1 max-w-64 p-2">
						{collapsed.map((tag) => (
							<TagBadge key={tag} tag={tag} />
						))}
					</TooltipContent>
				</Tooltip>
			)}
		</span>
	)
}
