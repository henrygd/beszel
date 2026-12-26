import { Trans, useLingui } from "@lingui/react/macro"
import { useStore } from "@nanostores/react"
import { LoaderCircleIcon, SettingsIcon, TagIcon, XIcon } from "lucide-react"
import { lazy, Suspense, useState } from "react"
import { TagBadge } from "@/components/tags/tag-badge"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogTitle } from "@/components/ui/dialog"
import {
	DropdownMenu,
	DropdownMenuCheckboxItem,
	DropdownMenuContent,
	DropdownMenuItem,
	DropdownMenuLabel,
	DropdownMenuSeparator,
	DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { isReadOnlyUser } from "@/lib/api"
import { $tagFilter, $tags, setTagFilter, tagKey, toggleTagFilter } from "@/lib/tags"
import { cn } from "@/lib/utils"

const ManageTagsContent = lazy(() => import("./manage-tags-dialog"))

/** Button and menu to filter the systems table by tag, with a link to manage tags */
export function TagFilterMenu({ activeTags }: { activeTags: string[] }) {
	const { t } = useLingui()
	const tags = useStore($tags)
	const filter = useStore($tagFilter)
	const [manageOpen, setManageOpen] = useState(false)
	const canManage = !isReadOnlyUser()

	if (!tags.length && !canManage) {
		return null
	}

	const active = activeTags.length > 0
	const filterKeys = new Set(filter.map(tagKey))

	return (
		<>
			<DropdownMenu>
				<DropdownMenuTrigger asChild>
					<Button
						variant="outline"
						className={cn("shrink-0 gap-2 px-3 max-w-56", active && "border-primary/40 bg-primary/5")}
						aria-label={t`Filter by tag`}
					>
						<TagIcon className="size-4 shrink-0" />
						{active ? (
							<>
								<span className="truncate max-lg:hidden">{activeTags.join(", ")}</span>
								{/* names don't fit next to the other controls on small screens */}
								<span className="lg:hidden tabular-nums">{activeTags.length}</span>
							</>
						) : (
							<span className="max-sm:sr-only">
								<Trans>Tags</Trans>
							</span>
						)}
					</Button>
				</DropdownMenuTrigger>
				<DropdownMenuContent align="end" className="min-w-56 max-w-72">
					{tags.length > 0 && (
						<>
							<DropdownMenuLabel className="text-xs font-normal text-muted-foreground">
								<Trans>Show systems with any of these tags</Trans>
							</DropdownMenuLabel>
							<div className="max-h-72 overflow-y-auto">
								{tags.map(({ name, systemIds }) => (
									<DropdownMenuCheckboxItem
										key={name}
										checked={filterKeys.has(tagKey(name))}
										onCheckedChange={() => toggleTagFilter(name)}
										// keep the menu open to pick several tags
										onSelect={(e) => e.preventDefault()}
										className="justify-between gap-3"
									>
										<TagBadge tag={name} />
										<span className="text-xs text-muted-foreground tabular-nums">{systemIds.length}</span>
									</DropdownMenuCheckboxItem>
								))}
							</div>
						</>
					)}
					{(active || canManage) && tags.length > 0 && <DropdownMenuSeparator />}
					{active && (
						<DropdownMenuItem onSelect={() => setTagFilter([])}>
							<XIcon className="size-4 me-2" />
							<Trans>Clear tag filter</Trans>
						</DropdownMenuItem>
					)}
					{canManage && (
						<DropdownMenuItem onSelect={() => setManageOpen(true)}>
							<SettingsIcon className="size-4 me-2" />
							<Trans>Manage tags</Trans>
						</DropdownMenuItem>
					)}
				</DropdownMenuContent>
			</DropdownMenu>
			{active && (
				<Button
					variant="ghost"
					size="icon"
					className="shrink-0 -ms-1"
					aria-label={t`Clear tag filter`}
					onClick={() => setTagFilter([])}
				>
					<XIcon className="size-4" />
				</Button>
			)}
			<Dialog open={manageOpen} onOpenChange={setManageOpen}>
				<DialogContent className="w-[90%] sm:max-w-md rounded-lg">
					<Suspense
						fallback={
							<>
								<DialogTitle className="sr-only">
									<Trans>Manage tags</Trans>
								</DialogTitle>
								<LoaderCircleIcon className="animate-spin size-8 opacity-60 mx-auto my-10" />
							</>
						}
					>
						<ManageTagsContent />
					</Suspense>
				</DialogContent>
			</Dialog>
		</>
	)
}
