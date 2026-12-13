import type { ContainerRecord } from "@/types"

/** Rows older than this relative to the newest fetched row are treated as stale. */
const staleAfterMs = 70_000

/**
 * Merges freshly fetched container records into the current table data, dropping stale rows.
 *
 * Stale rows (from removed or recreated containers, or systems that stopped reporting) stay in the
 * database until the hourly cleanup. The response is not ordered by `updated`, so the newest
 * timestamp has to come from every record, not just the first and last (#3006).
 */
export function mergeContainerRecords(items: ContainerRecord[], curItems: ContainerRecord[] = []): ContainerRecord[] {
	let lastUpdated = 0
	for (const item of items) {
		lastUpdated = Math.max(lastUpdated, item.updated)
	}
	const containerIds = new Set<string>()
	const newItems: ContainerRecord[] = []
	for (const item of items) {
		if (lastUpdated - item.updated < staleAfterMs) {
			containerIds.add(item.id)
			newItems.push(item)
		}
	}
	for (const item of curItems) {
		if (!containerIds.has(item.id) && lastUpdated - item.updated < staleAfterMs) {
			newItems.push(item)
		}
	}
	return newItems
}
