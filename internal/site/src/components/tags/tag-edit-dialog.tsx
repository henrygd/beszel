import { Trans, useLingui } from "@lingui/react/macro"
import { useStore } from "@nanostores/react"
import { ServerIcon } from "lucide-react"
import { useState } from "react"
import { TagBadge } from "@/components/tags/tag-badge"
import { Button } from "@/components/ui/button"
import {
	Dialog,
	DialogContent,
	DialogDescription,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { MultiSelect } from "@/components/ui/multi-select"
import { toast } from "@/components/ui/use-toast"
import { pb } from "@/lib/api"
import { $systems } from "@/lib/stores"
import { getRandomColor, getTagColorClasses, setTagSystems, tagColors } from "@/lib/tag-utils"
import { cn } from "@/lib/utils"
import type { TagRecord } from "@/types"

/** Edits `tag`, or creates a new one if it's null. Closed while `tag` is undefined. */
export function TagEditDialog({ tag, onClose }: { tag?: TagRecord | null; onClose: () => void }) {
	return (
		<Dialog open={tag !== undefined} onOpenChange={(open) => !open && onClose()}>
			<DialogContent className="sm:max-w-md">
				{/* DialogContent only mounts while open, so the form state starts fresh each time */}
				{tag !== undefined && <TagEditForm tag={tag} onClose={onClose} />}
			</DialogContent>
		</Dialog>
	)
}

function TagEditForm({ tag, onClose }: { tag: TagRecord | null; onClose: () => void }) {
	const { t } = useLingui()
	const systems = useStore($systems)
	const [name, setName] = useState(tag?.name ?? "")
	const [color, setColor] = useState(() => (tag ? tag.color || "blue" : getRandomColor()))
	const [systemIds, setSystemIds] = useState(
		() => new Set(tag ? systems.filter((system) => system.tags?.includes(tag.id)).map((system) => system.id) : [])
	)
	const [saving, setSaving] = useState(false)

	async function save(e: React.FormEvent) {
		e.preventDefault()
		setSaving(true)
		try {
			const data = { name: name.trim(), color }
			const tags = pb.collection<TagRecord>("tags")
			const { id } = tag ? await tags.update(tag.id, data) : await tags.create(data)
			await setTagSystems(id, systemIds)
			toast({ title: tag ? t`Tag updated` : t`Tag created` })
			onClose()
		} catch (e) {
			console.error("Failed to save tag", e)
			toast({
				title: tag ? t`Failed to update tag` : t`Failed to create tag`,
				description: (e as Error)?.message || t`Check logs for more details.`,
				variant: "destructive",
			})
			setSaving(false)
		}
	}

	return (
		<form onSubmit={save}>
			<DialogHeader>
				<DialogTitle>{tag ? <Trans>Edit Tag</Trans> : <Trans>Create New Tag</Trans>}</DialogTitle>
				<DialogDescription>
					{tag ? (
						<Trans>Update the tag name, color, and assigned systems.</Trans>
					) : (
						<Trans>Create a new tag and assign it to systems.</Trans>
					)}
				</DialogDescription>
			</DialogHeader>
			<div className="grid xs:grid-cols-[auto_1fr] gap-y-3 gap-x-4 items-center mt-4">
				<Label htmlFor="tag-name" className="xs:text-end">
					<Trans>Name</Trans>
				</Label>
				<Input
					id="tag-name"
					value={name}
					onChange={(e) => setName(e.target.value)}
					placeholder={t`e.g., Production, Development`}
					maxLength={50}
					pattern=".*\S.*"
					required
				/>
				<Label className="xs:text-end self-start pt-2">
					<Trans>Color</Trans>
				</Label>
				<div className="flex flex-col gap-2">
					<div className="flex flex-wrap gap-1.5">
						{tagColors.map((c) => (
							<button
								key={c}
								type="button"
								aria-label={c}
								aria-pressed={color === c}
								onClick={() => setColor(c)}
								className={cn(
									"size-6 rounded-full transition-all",
									getTagColorClasses(c),
									color === c && "ring-2 ring-offset-2 ring-primary"
								)}
							/>
						))}
					</div>
					<TagBadge tag={{ name: name || t`Preview`, color }} className="self-start" />
				</div>
				<Label htmlFor="tag-systems" className="xs:text-end">
					<Trans>Systems</Trans>
				</Label>
				<MultiSelect
					id="tag-systems"
					options={systems
						.map(({ id, name }) => ({ id, label: name }))
						.sort((a, b) => a.label.localeCompare(b.label))}
					selectedIds={systemIds}
					onChange={setSystemIds}
					icon={ServerIcon}
					placeholder={t`Select systems`}
					searchPlaceholder={t`Search systems`}
					emptyText={<Trans>No systems found.</Trans>}
				/>
			</div>
			<DialogFooter className="mt-4">
				<Button type="button" variant="outline" onClick={onClose}>
					<Trans>Cancel</Trans>
				</Button>
				<Button disabled={saving}>{tag ? <Trans>Save</Trans> : <Trans>Create</Trans>}</Button>
			</DialogFooter>
		</form>
	)
}
