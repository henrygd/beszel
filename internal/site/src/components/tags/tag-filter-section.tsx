import { Trans } from "@lingui/react/macro"
import { useStore } from "@nanostores/react"
import { TagIcon } from "lucide-react"
import { TagBadge } from "@/components/tags/tag-badge"
import { TableSettingsSection } from "@/components/ui/data-table-settings"
import { DropdownMenuCheckboxItem } from "@/components/ui/dropdown-menu"
import { $tags } from "@/lib/stores"
import type { SystemRecord } from "@/types"

/** Tag filter section for a table's settings menu */
export function TagFilterSection({
	selected,
	onChange,
	systemsByTag,
}: {
	selected: string[]
	onChange: (ids: string[]) => void
	systemsByTag: Record<string, SystemRecord[]>
}) {
	const tags = useStore($tags)
	return (
		<TableSettingsSection Icon={TagIcon} title={<Trans>Tags</Trans>}>
			<div className="max-h-64 overflow-y-auto min-w-48">
				{tags.length === 0 && (
					<p className="text-xs text-muted-foreground p-2">
						<Trans>No tags available</Trans>
					</p>
				)}
				{tags.map((tag) => (
					<DropdownMenuCheckboxItem
						key={tag.id}
						checked={selected.includes(tag.id)}
						onCheckedChange={(checked) =>
							onChange(checked ? [...selected, tag.id] : selected.filter((id) => id !== tag.id))
						}
						// keep the menu open to allow selecting several tags
						onSelect={(e) => e.preventDefault()}
						className="justify-between gap-3"
					>
						<TagBadge tag={tag} />
						<span className="text-xs text-muted-foreground">{systemsByTag[tag.id]?.length ?? 0}</span>
					</DropdownMenuCheckboxItem>
				))}
			</div>
		</TableSettingsSection>
	)
}
