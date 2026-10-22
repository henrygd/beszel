import { useStore } from "@nanostores/react"
import { useMemo } from "react"
import { sendInBatches } from "@/lib/api"
import { $systems, $tagsById } from "@/lib/stores"
import type { SystemRecord, TagRecord } from "@/types"

// Badge classes per tag color (Tailwind colors). Class names must stay literal so Tailwind picks them up.
const tagColorClasses: Record<string, string> = {
	red: "bg-red-500/15! text-red-600 dark:text-red-400",
	orange: "bg-orange-500/15! text-orange-600 dark:text-orange-400",
	amber: "bg-amber-500/15! text-amber-600 dark:text-amber-400",
	yellow: "bg-yellow-500/15! text-yellow-600 dark:text-yellow-400",
	lime: "bg-lime-500/15! text-lime-600 dark:text-lime-400",
	green: "bg-green-500/15! text-green-600 dark:text-green-400",
	emerald: "bg-emerald-500/15! text-emerald-600 dark:text-emerald-400",
	teal: "bg-teal-500/15! text-teal-600 dark:text-teal-400",
	cyan: "bg-cyan-500/15! text-cyan-600 dark:text-cyan-400",
	sky: "bg-sky-500/15! text-sky-600 dark:text-sky-400",
	blue: "bg-blue-500/15! text-blue-600 dark:text-blue-400",
	indigo: "bg-indigo-500/15! text-indigo-600 dark:text-indigo-400",
	violet: "bg-violet-500/15! text-violet-600 dark:text-violet-400",
	purple: "bg-purple-500/15! text-purple-600 dark:text-purple-400",
	fuchsia: "bg-fuchsia-500/15! text-fuchsia-600 dark:text-fuchsia-400",
	pink: "bg-pink-500/15! text-pink-600 dark:text-pink-400",
	rose: "bg-rose-500/15! text-rose-600 dark:text-rose-400",
}

/** Tag color names, in picker order */
export const tagColors = Object.keys(tagColorClasses)

export function getRandomColor(): string {
	return tagColors[Math.floor(Math.random() * tagColors.length)]
}

/** Classes for a tag color (also used for the color picker swatches) */
export function getTagColorClasses(color?: string): string {
	return tagColorClasses[color || "blue"] || tagColorClasses.blue
}

/** Tag records for the given tag ids, sorted by name and kept in sync with the tags store */
export function useTags(ids: string[] | undefined): TagRecord[] {
	const tagsById = useStore($tagsById)
	return useMemo(
		() =>
			(ids ?? [])
				.map((id) => tagsById[id])
				.filter(Boolean)
				.sort((a, b) => a.name.localeCompare(b.name)),
		[ids, tagsById]
	)
}

/** Map of tag id -> systems with that tag, preserving system order */
export function groupSystemsByTag(systems: SystemRecord[]): Record<string, SystemRecord[]> {
	const groups: Record<string, SystemRecord[]> = {}
	for (const system of systems) {
		for (const tagId of system.tags ?? []) {
			groups[tagId] ??= []
			groups[tagId].push(system)
		}
	}
	return groups
}

/**
 * Add or remove a tag so that exactly `systemIds` have it. Uses PocketBase's `tags+` / `tags-`
 * modifiers so each system's other tags are never overwritten with stale data.
 */
export async function setTagSystems(tagId: string, systemIds: Set<string>) {
	const changed = $systems.get().filter((system) => !!system.tags?.includes(tagId) !== systemIds.has(system.id))
	await sendInBatches(changed, (batch, { id }) =>
		batch.collection("systems").update(id, { [systemIds.has(id) ? "tags+" : "tags-"]: tagId })
	)
}
