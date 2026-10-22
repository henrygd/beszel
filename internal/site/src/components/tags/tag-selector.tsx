import { Trans, useLingui } from "@lingui/react/macro"
import { useStore } from "@nanostores/react"
import { TagIcon, XIcon } from "lucide-react"
import { TagBadge } from "@/components/tags/tag-badge"
import { MultiSelect } from "@/components/ui/multi-select"
import { toast } from "@/components/ui/use-toast"
import { pb } from "@/lib/api"
import { $tags, $tagsById } from "@/lib/stores"
import { getRandomColor, useTags } from "@/lib/tag-utils"
import type { TagRecord } from "@/types"

/** Pick tags by id, or create new ones by name */
export function TagSelector({
	id,
	selectedTags,
	onChange,
}: {
	id: string
	selectedTags: string[]
	onChange: (ids: string[]) => void
}) {
	const { t } = useLingui()
	const tags = useStore($tags)
	const selected = useTags(selectedTags)

	async function createTag(name: string) {
		try {
			const tag = await pb.collection("tags").create<TagRecord>({ name, color: getRandomColor() })
			$tagsById.setKey(tag.id, tag)
			onChange([...selectedTags, tag.id])
		} catch (e) {
			console.error("Failed to create tag", e)
			toast({
				title: t`Failed to create tag`,
				description: (e as Error)?.message || t`Check logs for more details.`,
				variant: "destructive",
			})
		}
	}

	return (
		<div className="flex flex-col gap-2 min-w-0">
			<MultiSelect
				id={id}
				options={tags.map((tag) => ({ id: tag.id, label: tag.name, tag }))}
				selectedIds={new Set(selectedTags)}
				onChange={(ids) => onChange([...ids])}
				onCreate={createTag}
				icon={TagIcon}
				placeholder={t`Select tags...`}
				searchPlaceholder={t`Search or create tag...`}
				emptyText={<Trans>Type a name and press Enter to create a tag.</Trans>}
				renderOption={({ tag }) => <TagBadge tag={tag} />}
			/>
			{selected.length > 0 && (
				<div className="flex flex-wrap gap-1.5">
					{selected.map((tag) => (
						<TagBadge key={tag.id} tag={tag}>
							<button
								type="button"
								aria-label={t`Remove ${tag.name}`}
								className="ms-1 rounded-full pointer-events-auto hover:bg-black/10 dark:hover:bg-white/20"
								onClick={() => onChange(selectedTags.filter((tagId) => tagId !== tag.id))}
							>
								<XIcon className="size-3" />
							</button>
						</TagBadge>
					))}
				</div>
			)}
		</div>
	)
}
