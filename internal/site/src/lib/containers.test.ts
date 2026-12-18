import { expect, test } from "bun:test"
import { mergeContainerRecords } from "./containers"
import type { ContainerRecord } from "@/types"

const now = 1_700_000_000_000

function record(id: string, system: string, secondsAgo: number): ContainerRecord {
	return { id, system, updated: now - secondsAgo * 1000 } as ContainerRecord
}

const ids = (items: ContainerRecord[]) => items.map((item) => item.id).sort()

// the all-systems request comes back ordered by container id, so after containers are
// recreated the stale rows can sit at both ends of the response (#3006)
test("keeps current containers when stale rows are first and last", () => {
	const items = [
		record("0f1e2d3c4b5a", "a", 120),
		record("5a5a5a5a5a5a", "a", 0),
		record("b0b0b0b0b0b0", "a", 0),
		record("f00df00df00d", "a", 120),
	]
	expect(ids(mergeContainerRecords(items))).toEqual(["5a5a5a5a5a5a", "b0b0b0b0b0b0"])
})

test("keeps containers from systems that report at different times within an interval", () => {
	const items = [record("aaaa", "a", 0), record("bbbb", "b", 55), record("cccc", "c", 30)]
	expect(ids(mergeContainerRecords(items))).toEqual(["aaaa", "bbbb", "cccc"])
})

test("hides containers of a system that stopped reporting", () => {
	const items = [record("aaaa", "a", 0), record("bbbb", "b", 20 * 60), record("cccc", "a", 50)]
	expect(ids(mergeContainerRecords(items))).toEqual(["aaaa", "cccc"])
})

test("refreshing one system keeps other current rows and drops stale ones", () => {
	const curItems = [
		record("aaaa", "a", 60),
		record("bbbb", "b", 30),
		record("dddd", "d", 20 * 60), // system d stopped reporting
		record("gone", "a", 130), // removed from system a two ticks ago
	]
	const items = [record("aaaa", "a", 0), record("new1", "a", 0)]
	const merged = mergeContainerRecords(items, curItems)
	expect(ids(merged)).toEqual(["aaaa", "bbbb", "new1"])
	// fetched records replace the current ones
	expect(merged.find((item) => item.id === "aaaa")?.updated).toBe(now)
})

test("works without current items", () => {
	expect(ids(mergeContainerRecords([record("aaaa", "a", 0)], undefined))).toEqual(["aaaa"])
})
