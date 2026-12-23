import { describe, expect, test } from "bun:test"
import { hasDiskIO } from "../src/components/routes/system/charts/disk-io"
import type { SystemStatsRecord } from "../src/types"

const records = (...stats: unknown[]) => stats.map((s, i) => ({ created: i, stats: s })) as SystemStatsRecord[]
const zero = { rb: 0, wb: 0 }

describe("hasDiskIO", () => {
	test("is false for a filesystem without I/O counters, such as tmpfs", () => {
		expect(hasDiskIO(records({ efs: { cache: zero } }, null, { efs: { cache: zero } }), "cache")).toBe(false)
	})

	test("is true for an idle disk with cumulative totals", () => {
		expect(hasDiskIO(records({ efs: { hdd: { ...zero, tr: 4096 } } }), "hdd")).toBe(true)
	})

	test("is true if an older agent without totals reported I/O in the range", () => {
		expect(hasDiskIO(records({ efs: { hdd: zero } }, { efs: { hdd: { rb: 0, wb: 10 } } }), "hdd")).toBe(true)
	})

	test("checks the root disk without a name", () => {
		expect(hasDiskIO(records({ dio: [0, 0], efs: { hdd: { rb: 1, wb: 1 } } }))).toBe(false)
		expect(hasDiskIO(records({ dio: [0, 0], diot: [0, 512] }))).toBe(true)
		expect(hasDiskIO(records({ dio: [7, 0] }))).toBe(true)
	})
})
