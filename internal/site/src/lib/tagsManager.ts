import { pb } from "@/lib/api"
import { $tagsById } from "@/lib/stores"
import type { TagRecord } from "@/types"

const COLLECTION = pb.collection<TagRecord>("tags")

// biome-ignore lint/suspicious/noConfusingVoidType: typescript rocks
let unsub: (() => void) | undefined | void

/** Load all tags into the shared tags store */
export async function refresh() {
	try {
		const tags = await COLLECTION.getFullList()
		$tagsById.set(Object.fromEntries(tags.map((tag) => [tag.id, tag])))
	} catch (error: any) {
		// Ignore auto-cancellation errors
		if (!error.isAbort) {
			console.error("Failed to load tags:", error)
		}
	}
}

/** Subscribe to real-time tag updates */
export async function subscribe() {
	try {
		unsub = await COLLECTION.subscribe("*", ({ action, record }) => {
			// setting undefined removes the key
			$tagsById.setKey(record.id, (action === "delete" ? undefined : record) as TagRecord)
		})
	} catch (error) {
		console.error("Failed to subscribe to tags collection:", error)
	}
}

/** Unsubscribe from real-time tag updates */
export const unsubscribe = () => (unsub = unsub?.())
