import { Trans, useLingui } from "@lingui/react/macro"
import { useStore } from "@nanostores/react"
import { XIcon } from "lucide-react"
import { useState } from "react"
import { TagBadge } from "@/components/tags/tag-badge"
import { $userSettings } from "@/lib/stores"
import { $tags, addTags, cleanTag, limitTagLength, MAX_TAGS, pickedTagColor, tagColorClass, tagKey } from "@/lib/tags"
import { cn } from "@/lib/utils"

const MAX_SUGGESTIONS = 12

/**
 * Edits a list of tags. Type a tag and press Enter or comma to add it, or pick an existing
 * tag from the suggestions. Tags that exist on other systems keep their spelling.
 *
 * Text that wasn't added yet is submitted with the form as `name`. It isn't added on blur, since
 * that changes the layout and moves the submit button away while it's being clicked.
 */
export function TagInput({
	id,
	name,
	value,
	onChange,
}: {
	id?: string
	name?: string
	value: string[]
	onChange: (tags: string[]) => void
}) {
	const { t } = useLingui()
	const allTags = useStore($tags)
	const { tagColors } = useStore($userSettings, { keys: ["tagColors"] })
	const [text, setText] = useState("")

	const selected = new Set(value.map(tagKey))
	const query = tagKey(cleanTag(text))
	// most used first, then by name
	const suggestions = allTags
		.filter(({ name }) => !selected.has(tagKey(name)) && tagKey(name).includes(query))
		.sort((a, b) => b.systemIds.length - a.systemIds.length)
		.slice(0, MAX_SUGGESTIONS)
	const full = value.length >= MAX_TAGS

	function add(...tags: string[]) {
		setText("")
		const next = addTags(value, tags, allTags)
		if (next.length > value.length) {
			onChange(next)
		}
	}

	const remove = (tag: string) => onChange(value.filter((t) => t !== tag))

	return (
		// contain:inline-size keeps added tags from widening an auto-sized dialog; they wrap instead
		<div className="grid gap-2 min-w-0 [contain:inline-size]">
			{/* a label, so clicking anywhere in the box focuses the input */}
			<label className="flex flex-wrap items-center gap-1.5 min-h-10 w-full rounded-md border border-input bg-background px-2 py-1.5 text-sm ring-offset-background cursor-text has-focus-visible:outline-hidden has-focus-visible:ring-2 has-focus-visible:ring-ring has-focus-visible:ring-offset-2">
				{value.map((tag) => (
					<TagBadge key={tag} tag={tag} className="pe-1">
						<button
							type="button"
							aria-label={t`Remove ${tag}`}
							className="rounded-full p-0.5 opacity-70 hover:opacity-100 hover:bg-current/15"
							onClick={() => remove(tag)}
						>
							<XIcon className="size-3" />
						</button>
					</TagBadge>
				))}
				<input
					id={id}
					name={name}
					value={text}
					disabled={full}
					placeholder={value.length ? "" : t`Add tags...`}
					className="flex-1 min-w-24 h-6 px-1 bg-transparent outline-hidden placeholder:text-muted-foreground disabled:cursor-not-allowed"
					onChange={(e) => {
						// a comma adds the tag, and pasting "a, b, c" adds each one
						const parts = e.target.value.split(",")
						const last = parts.pop() ?? ""
						if (parts.length) {
							add(...parts)
						}
						// limited here because maxLength would cut off a pasted list
						setText(limitTagLength(last.trimStart()))
					}}
					onKeyDown={(e) => {
						// Enter and Backspace edit the unfinished word while typing with an input method (e.g. Chinese)
						if (e.nativeEvent.isComposing) {
							return
						}
						if (e.key === "Enter") {
							// don't submit the form
							e.preventDefault()
							add(text)
						} else if (e.key === "Backspace" && !text && value.length) {
							remove(value[value.length - 1])
						}
					}}
				/>
			</label>
			{suggestions.length > 0 && !full && (
				<div className="flex flex-wrap items-center gap-1.5 text-xs text-muted-foreground">
					<span>
						<Trans>Existing:</Trans>
					</span>
					{suggestions.map(({ name }) => (
						<button
							type="button"
							key={name}
							className={cn(
								"rounded-full px-2 py-0.5 font-medium leading-4 opacity-75 hover:opacity-100",
								tagColorClass(name, pickedTagColor(name, tagColors))
							)}
							// keep the focus in the input
							onMouseDown={(e) => e.preventDefault()}
							onClick={() => add(name)}
						>
							+ {name}
						</button>
					))}
				</div>
			)}
		</div>
	)
}
