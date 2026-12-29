import { plural, t as tCore } from "@lingui/core/macro"
import { Trans, useLingui } from "@lingui/react/macro"
import { useStore } from "@nanostores/react"
import { ArrowLeftIcon, PencilIcon, PlusIcon, ServerIcon, Trash2Icon } from "lucide-react"
import { type FormEvent, useState } from "react"
import { MultiSelect } from "@/components/network-monitors-table/monitor-dialog"
import { TagBadge } from "@/components/tags/tag-badge"
import { TagColorPicker } from "@/components/tags/tag-color-picker"
import { Button } from "@/components/ui/button"
import { DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { toast } from "@/components/ui/use-toast"
import { pb, saveUserSettings } from "@/lib/api"
import { $systems, $userSettings } from "@/lib/stores"
import {
	$tagFilter,
	$tags,
	cleanTag,
	MAX_TAG_LENGTH,
	pickedTagColor,
	replaceTag,
	setTagFilter,
	type TagColor,
	type TagInfo,
	tagKey,
	updateTagColors,
} from "@/lib/tags"

/**
 * Content of the manage tags dialog: lists every tag, and renames, deletes or assigns
 * one to systems by rewriting the tags of each system that changes.
 */
export default function ManageTagsContent() {
	const tags = useStore($tags)
	// tag being edited, null for a new tag, undefined for the list
	const [editing, setEditing] = useState<TagInfo | null>()

	if (editing !== undefined) {
		return <EditTag tag={editing} onDone={() => setEditing(undefined)} />
	}
	return (
		<>
			<DialogHeader>
				<DialogTitle>
					<Trans>Manage tags</Trans>
				</DialogTitle>
				<DialogDescription>
					<Trans>Rename, recolor or delete tags, or add a tag to many systems at once.</Trans>
				</DialogDescription>
			</DialogHeader>
			<div className="max-h-[min(24rem,60vh)] overflow-y-auto -mx-2 px-2">
				{tags.length === 0 && (
					<p className="py-6 text-center text-sm text-muted-foreground">
						<Trans>No tags yet. Create one, or add tags when editing a system.</Trans>
					</p>
				)}
				{tags.map((tag) => (
					<TagRow key={tag.name} tag={tag} onEdit={() => setEditing(tag)} />
				))}
			</div>
			<DialogFooter>
				<Button onClick={() => setEditing(null)}>
					<PlusIcon className="size-4 me-1.5" />
					<Trans>New tag</Trans>
				</Button>
			</DialogFooter>
		</>
	)
}

function TagRow({ tag, onEdit }: { tag: TagInfo; onEdit: () => void }) {
	const { t } = useLingui()
	const [confirming, setConfirming] = useState(false)
	const count = tag.systemIds.length
	return (
		<div className="flex items-center gap-3 py-1.5 border-b last:border-b-0 min-h-11">
			<TagBadge tag={tag.name} />
			<span className="text-xs text-muted-foreground tabular-nums">
				{plural(count, { one: "# system", other: "# systems" })}
			</span>
			<div className="ms-auto flex items-center gap-1">
				{confirming ? (
					<>
						<Button size="sm" variant="ghost" onClick={() => setConfirming(false)}>
							<Trans>Cancel</Trans>
						</Button>
						<Button
							size="sm"
							variant="destructive"
							onClick={async () => {
								if (await saveTag(tag.name, null, new Set(), null)) {
									toast({ title: t`Tag deleted` })
								}
							}}
						>
							<Trans>Delete</Trans>
						</Button>
					</>
				) : (
					<>
						<Button
							size="icon"
							variant="ghost"
							className="size-8"
							aria-label={t`Edit ${{ foo: tag.name }}`}
							onClick={onEdit}
						>
							<PencilIcon className="size-4" />
						</Button>
						<Button
							size="icon"
							variant="ghost"
							className="size-8"
							aria-label={t`Delete ${tag.name}`}
							onClick={() => setConfirming(true)}
						>
							<Trash2Icon className="size-4" />
						</Button>
					</>
				)}
			</div>
		</div>
	)
}

function EditTag({ tag, onDone }: { tag: TagInfo | null; onDone: () => void }) {
	const { t } = useLingui()
	const systems = useStore($systems)
	const [name, setName] = useState(tag?.name ?? "")
	const [systemIds, setSystemIds] = useState(() => new Set(tag?.systemIds))
	const [saving, setSaving] = useState(false)
	const allTags = useStore($tags)
	const cleanName = cleanTag(name)
	// another tag that already has this name, which the tag would merge into
	const existing = allTags.find(
		(other) => tagKey(other.name) === tagKey(cleanName) && (!tag || tagKey(tag.name) !== tagKey(cleanName))
	)
	const newName = existing?.name ?? cleanName
	// color picked in this form, null for automatic, undefined if not changed
	const [newColor, setNewColor] = useState<TagColor | null>()
	const { tagColors } = useStore($userSettings, { keys: ["tagColors"] })
	// a renamed tag keeps its color, but one that merges into another tag gets that tag's color
	const color = newColor === undefined ? pickedTagColor(tag && !existing ? tag.name : newName, tagColors) : newColor

	async function submit(e: FormEvent) {
		e.preventDefault()
		setSaving(true)
		if (await saveTag(tag?.name ?? null, newName, systemIds, color)) {
			toast({ title: tag ? t`Tag updated` : t`Tag created` })
			onDone()
		} else {
			setSaving(false)
		}
	}

	return (
		<form onSubmit={submit}>
			<DialogHeader>
				<DialogTitle className="flex items-center gap-2">
					<Button
						type="button"
						size="icon"
						variant="ghost"
						className="size-7 -ms-1"
						aria-label={t`Back`}
						onClick={onDone}
					>
						<ArrowLeftIcon className="size-4" />
					</Button>
					{tag ? <Trans>Edit tag</Trans> : <Trans>New tag</Trans>}
				</DialogTitle>
				<DialogDescription className="sr-only">
					<Trans>Set the tag name, its color and the systems that have it.</Trans>
				</DialogDescription>
			</DialogHeader>
			<div className="grid xs:grid-cols-[auto_1fr] gap-y-3 gap-x-4 items-center my-5">
				<Label htmlFor="tag-name" className="xs:text-end">
					<Trans>Name</Trans>
				</Label>
				<div className="flex items-center gap-3 min-w-0">
					<Input
						id="tag-name"
						value={name}
						onChange={(e) => setName(e.target.value.replaceAll(",", ""))}
						maxLength={MAX_TAG_LENGTH}
						pattern=".*\S.*"
						required
						autoFocus
					/>
					{newName && <TagBadge tag={newName} color={color} className="shrink-0" />}
				</div>
				{existing && (
					<p className="xs:col-start-2 text-xs text-muted-foreground">
						{tag ? (
							<Trans>This tag already exists, so the two will be merged. This can't be undone.</Trans>
						) : (
							<Trans>This tag already exists. It will be added to the selected systems.</Trans>
						)}
					</p>
				)}
				<span id="tag-color" className="text-sm font-medium leading-none xs:text-end">
					<Trans>Color</Trans>
				</span>
				<TagColorPicker value={color} onChange={setNewColor} aria-labelledby="tag-color" />
				<p className="xs:col-start-2 -mt-1 text-xs text-muted-foreground">
					<Trans>Only you see the colors you pick.</Trans>
				</p>
				<Label htmlFor="tag-systems" className="xs:text-end">
					<Trans>Systems</Trans>
				</Label>
				<MultiSelect
					id="tag-systems"
					options={systems.map(({ id, name }) => ({ id, label: name })).sort((a, b) => a.label.localeCompare(b.label))}
					selectedIds={systemIds}
					onChange={setSystemIds}
					icon={ServerIcon}
					placeholder={t`Select systems`}
					searchPlaceholder={t`Search systems`}
					emptyText={<Trans>No systems found.</Trans>}
				/>
				{/* tags only exist on systems, so saving without any would drop the tag */}
				{systemIds.size === 0 && (
					<p className="xs:col-start-2 text-xs text-muted-foreground">
						<Trans>Select at least one system to save the tag.</Trans>
					</p>
				)}
			</div>
			<DialogFooter>
				<Button type="button" variant="outline" onClick={onDone}>
					<Trans>Cancel</Trans>
				</Button>
				<Button type="submit" disabled={saving || systemIds.size === 0}>
					<Trans>Save</Trans>
				</Button>
			</DialogFooter>
		</form>
	)
}

/**
 * Gives tag `to` to exactly the systems in `systemIds`, replacing tag `from` wherever it was.
 * With a null `from` it adds a new tag; with a null `to` it deletes `from`.
 * Also saves the user's `color` for the tag, or null for an automatic one.
 * Returns whether it succeeded, showing an error toast if not.
 */
async function saveTag(
	from: string | null,
	to: string | null,
	systemIds: Set<string>,
	color: TagColor | null
): Promise<boolean> {
	const updates: { id: string; tags: string[] }[] = []
	for (const system of $systems.get()) {
		const tags = system.tags ?? []
		const next = replaceTag(tags, from, systemIds.has(system.id) ? to : null)
		if (next.length !== tags.length || next.some((tag, i) => tag !== tags[i])) {
			updates.push({ id: system.id, tags: next })
		}
	}
	try {
		for (let i = 0; i < updates.length; i += 20) {
			const batch = pb.createBatch()
			for (const { id, tags } of updates.slice(i, i + 20)) {
				batch.collection("systems").update(id, { tags })
			}
			// every batch shares one request key, so disable auto-cancel or they abort each other
			await batch.send({ requestKey: null })
		}
		const { tagColors } = $userSettings.get()
		const hadColor = [from, to].some((tag) => tag !== null && tagColors?.[tagKey(tag)])
		if (color || hadColor) {
			await saveUserSettings((saved) => ({ tagColors: updateTagColors(saved.tagColors, from, to, color) }))
		}
	} catch (e) {
		console.error("Failed to save tag", e)
		toast({
			title: tCore`Failed to save tag`,
			description: (e as Error)?.message || tCore`Check logs for more details.`,
			variant: "destructive",
		})
		return false
	}
	// keep the systems table filter in step with a renamed or deleted tag
	if (from) {
		const filter = $tagFilter.get()
		if (filter.some((tag) => tagKey(tag) === tagKey(from))) {
			setTagFilter(filter.flatMap((tag) => (tagKey(tag) !== tagKey(from) ? [tag] : to && systemIds.size ? [to] : [])))
		}
	}
	return true
}
