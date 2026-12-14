import { describe, expect, test } from "bun:test"
import { createDocumentVisibilityStore } from "../src/lib/use-document-visible"

// A minimal stand-in for `document`, since the Bun test runner has no DOM.
function fakeDocument(initial: DocumentVisibilityState) {
	const listeners = new Set<() => void>()
	return {
		visibilityState: initial,
		addEventListener: (_type: string, fn: () => void) => listeners.add(fn),
		removeEventListener: (_type: string, fn: () => void) => listeners.delete(fn),
		setVisibility(state: DocumentVisibilityState) {
			this.visibilityState = state
			for (const fn of listeners) fn()
		},
		listenerCount: () => listeners.size,
	}
}

describe("document visibility store", () => {
	test("reports a visible page as visible", () => {
		const doc = fakeDocument("visible")
		expect(createDocumentVisibilityStore(doc as unknown as Document).getSnapshot()).toBe(true)
	})

	test("reports a hidden tab as not visible", () => {
		const doc = fakeDocument("hidden")
		expect(createDocumentVisibilityStore(doc as unknown as Document).getSnapshot()).toBe(false)
	})

	test("notifies subscribers when the tab is hidden and shown again", () => {
		const doc = fakeDocument("visible")
		const store = createDocumentVisibilityStore(doc as unknown as Document)
		const seen: boolean[] = []
		const unsubscribe = store.subscribe(() => seen.push(store.getSnapshot()))

		doc.setVisibility("hidden")
		doc.setVisibility("visible")
		expect(seen).toEqual([false, true])

		unsubscribe()
		expect(doc.listenerCount()).toBe(0)
	})
})
