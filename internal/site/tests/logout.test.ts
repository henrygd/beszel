import { expect, mock, test } from "bun:test"
import type { SystemRecord } from "../src/types"

mock.module("@lingui/core/macro", () => ({
	t: (strings: string | TemplateStringsArray) => (typeof strings === "string" ? strings : (strings?.[0] ?? "")),
	plural: (_count: number, forms: { other?: string }) => forms.other ?? "",
}))
const storage = new Map<string, string>()
globalThis.sessionStorage ??= {
	setItem: (key: string, value: string) => void storage.set(key, value),
	getItem: (key: string) => storage.get(key) ?? null,
} as unknown as Storage

// utils, stores and api import each other; this order initializes them all
await import("../src/lib/utils")
const { $allSystemsById, $downSystems, $pausedSystems, $upSystems } = await import("../src/lib/stores")
const { logOut } = await import("../src/lib/api")
const systemsManager = await import("../src/lib/systemsManager")

test("logging out clears the systems of every status", () => {
	systemsManager.init()
	for (const status of ["up", "down", "paused"]) {
		systemsManager.add({ id: status, name: status, status, info: { cpu: 1 } } as unknown as SystemRecord)
	}
	const stores = [$allSystemsById, $upSystems, $downSystems, $pausedSystems]
	expect(stores.map((store) => Object.keys(store.get()).length)).toEqual([3, 1, 1, 1])

	logOut()
	expect(stores.map((store) => Object.keys(store.get()).length)).toEqual([0, 0, 0, 0])
})
