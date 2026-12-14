import { useSyncExternalStore } from "react"

type VisibilityDocument = Pick<Document, "visibilityState" | "addEventListener" | "removeEventListener">

/** Creates a store that reports whether the page is visible, i.e. not in a background tab or minimized window. */
export function createDocumentVisibilityStore(doc: VisibilityDocument) {
	return {
		subscribe(onChange: () => void) {
			doc.addEventListener("visibilitychange", onChange)
			return () => doc.removeEventListener("visibilitychange", onChange)
		},
		getSnapshot: () => doc.visibilityState !== "hidden",
	}
}

const alwaysVisible = () => true
const noopSubscribe = () => () => {}
const store = typeof document === "undefined" ? null : createDocumentVisibilityStore(document)

/**
 * Whether the page is visible. Hidden tabs keep running JavaScript and receiving data,
 * so work that only matters on screen (like redrawing charts) can pause until the tab is shown again.
 */
export function useDocumentVisible() {
	return useSyncExternalStore(store?.subscribe ?? noopSubscribe, store?.getSnapshot ?? alwaysVisible, alwaysVisible)
}
