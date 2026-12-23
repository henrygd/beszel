import { atom, computed, type ReadableAtom } from "nanostores"
import { $systems } from "@/lib/stores"
import type { SystemRecord } from "@/types"

/** Most tags a system can have (must match MaxTags in internal/hub/systems/tags.go) */
export const MAX_TAGS = 20
/** Most characters a tag can have (must match MaxTagLength in internal/hub/systems/tags.go) */
export const MAX_TAG_LENGTH = 32

// Classes per tag color: hues far enough apart to tell at a glance. Class names must stay
// literal so Tailwind picks them up. The names are stored in user settings, so don't rename
// them, and the order decides the automatic colors.
const TAG_COLORS = {
	red: { badge: "bg-red-500/15 text-red-700 dark:text-red-300", swatch: "bg-red-500" },
	orange: { badge: "bg-orange-500/15 text-orange-700 dark:text-orange-300", swatch: "bg-orange-500" },
	yellow: { badge: "bg-yellow-500/15 text-yellow-700 dark:text-yellow-300", swatch: "bg-yellow-500" },
	green: { badge: "bg-green-500/15 text-green-700 dark:text-green-300", swatch: "bg-green-500" },
	teal: { badge: "bg-teal-500/15 text-teal-700 dark:text-teal-300", swatch: "bg-teal-500" },
	sky: { badge: "bg-sky-500/15 text-sky-700 dark:text-sky-300", swatch: "bg-sky-500" },
	indigo: { badge: "bg-indigo-500/15 text-indigo-700 dark:text-indigo-300", swatch: "bg-indigo-500" },
	purple: { badge: "bg-purple-500/15 text-purple-700 dark:text-purple-300", swatch: "bg-purple-500" },
	pink: { badge: "bg-pink-500/15 text-pink-700 dark:text-pink-300", swatch: "bg-pink-500" },
} as const

export type TagColor = keyof typeof TAG_COLORS

/** Colors a user picked for tags, by tagKey. Tags that aren't in it get an automatic color. */
export type TagColors = Record<string, TagColor>

/** Every color a tag can have */
export const tagColorNames = Object.keys(TAG_COLORS) as TagColor[]

/** Tags are compared ignoring case */
export const tagKey = (tag: string) => tag.toLowerCase()

/** Sorts tags by name, with numbers in numeric order so "rack-2" comes before "rack-10" */
export const compareTags = (a: string, b: string) => a.localeCompare(b, undefined, { numeric: true })

/** Color of a tag that the user didn't pick one for, the same for every spelling of it */
function autoTagColor(tag: string): TagColor {
	// FNV-1a hash of the lowercased tag
	let hash = 2166136261
	for (const char of tagKey(tag)) {
		hash ^= char.codePointAt(0) ?? 0
		hash = Math.imul(hash, 16777619)
	}
	return tagColorNames[(hash >>> 0) % tagColorNames.length]
}

/** The color picked for a tag, or null if it has an automatic one */
export function pickedTagColor(tag: string, colors?: TagColors): TagColor | null {
	const color = colors?.[tagKey(tag)]
	// ignore colors this version doesn't know
	return color && color in TAG_COLORS ? color : null
}

/** The color a tag is shown in: the picked one, or its automatic color */
export const shownTagColor = (tag: string, colors?: TagColors) => pickedTagColor(tag, colors) ?? autoTagColor(tag)

/** Badge classes for a tag, in `color` or its automatic color */
export const tagColorClass = (tag: string, color?: TagColor | null) => TAG_COLORS[color ?? autoTagColor(tag)].badge

/** Background class of a solid swatch of a color */
export const tagSwatchClass = (color: TagColor) => TAG_COLORS[color].swatch

/**
 * Picked colors after tag `from` is saved as `to` in `color` (null for automatic).
 * `from` is null for a new tag, and `to` is null for a deleted one.
 */
export function updateTagColors(
	colors: TagColors | undefined,
	from: string | null,
	to: string | null,
	color: TagColor | null
): TagColors {
	const next = { ...colors }
	for (const tag of [from, to]) {
		if (tag !== null) {
			delete next[tagKey(tag)]
		}
	}
	if (to !== null && color) {
		next[tagKey(to)] = color
	}
	return next
}

/** Trims a tag and collapses inner whitespace, like the hub does on save */
export const cleanTag = (tag: string) => tag.trim().replace(/\s+/g, " ")

/** Cuts text to the longest a tag can be, counting characters like the hub does */
export const limitTagLength = (text: string) => [...text].slice(0, MAX_TAG_LENGTH).join("")

export type TagInfo = {
	/** Spelling shown for the tag (the first one found, by system name) */
	name: string
	/** Ids of the systems with the tag */
	systemIds: string[]
}

/** Every tag on visible systems, sorted by name */
export const $tags: ReadableAtom<TagInfo[]> = computed($systems, (systems) => {
	const tags = new Map<string, TagInfo>()
	for (const system of [...systems].sort((a, b) => a.name.localeCompare(b.name))) {
		for (const tag of system.tags ?? []) {
			const key = tagKey(tag)
			const info = tags.get(key)
			if (info) {
				info.systemIds.push(system.id)
			} else {
				tags.set(key, { name: tag, systemIds: [system.id] })
			}
		}
	}
	return [...tags.values()].sort((a, b) => compareTags(a.name, b.name))
})

/** Whether a system has a tag, ignoring case */
export const systemHasTag = (system: SystemRecord, tag: string) => !!system.tags?.some((t) => tagKey(t) === tagKey(tag))

/**
 * Adds tags to a list, cleaned up and without duplicates, up to MAX_TAGS. A tag that is
 * already in `allTags` gets its spelling, so "prod" doesn't become a second "Prod".
 */
export function addTags(current: string[], tags: string[], allTags: TagInfo[]): string[] {
	const next = [...current]
	const keys = new Set(current.map(tagKey))
	for (const text of tags) {
		const tag = limitTagLength(cleanTag(text)).trimEnd()
		const key = tagKey(tag)
		if (!tag || next.length >= MAX_TAGS || keys.has(key)) {
			continue
		}
		keys.add(key)
		next.push(allTags.find(({ name }) => tagKey(name) === key)?.name ?? tag)
	}
	return next
}

/** A system's tags with `from` replaced by `to` (in its place, or at the end), or removed if `to` is null */
export function replaceTag(tags: string[], from: string | null, to: string | null): string[] {
	const keys = new Set([from, to].filter((tag) => tag !== null).map(tagKey))
	const next: string[] = []
	let placed = !to
	for (const tag of tags) {
		if (!keys.has(tagKey(tag))) {
			next.push(tag)
		} else if (!placed) {
			// the first of `from` or an existing spelling of `to` becomes `to`
			next.push(to as string)
			placed = true
		}
	}
	if (!placed) {
		next.push(to as string)
	}
	return next
}

const tagFilterKey = "besz-tagFilter"

/** Tags the systems table is filtered by (systems with any of them are shown) */
export const $tagFilter = atom<string[]>(JSON.parse(globalThis.localStorage?.getItem(tagFilterKey) ?? "[]"))

export function setTagFilter(tags: string[]) {
	$tagFilter.set(tags)
	globalThis.localStorage?.setItem(tagFilterKey, JSON.stringify(tags))
}

/** Adds a tag to the filter, or removes it if it's already there */
export function toggleTagFilter(tag: string) {
	const filter = $tagFilter.get()
	const has = filter.some((t) => tagKey(t) === tagKey(tag))
	setTagFilter(has ? filter.filter((t) => tagKey(t) !== tagKey(tag)) : [...filter, tag])
}

/** Grouping value of systems without tags, when the systems table is grouped by tag (tags can't be empty) */
export const UNTAGGED = ""

const collapsedTagGroupsKey = "besz-collapsedTagGroups"

/** Tag groups collapsed in the systems table, by tagKey, kept between visits */
export const $collapsedTagGroups = atom<string[]>(
	JSON.parse(globalThis.localStorage?.getItem(collapsedTagGroupsKey) ?? "[]")
)

export function setCollapsedTagGroups(keys: string[]) {
	$collapsedTagGroups.set(keys)
	globalThis.localStorage?.setItem(collapsedTagGroupsKey, JSON.stringify(keys))
}
