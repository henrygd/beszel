import { expect, mock, test } from "bun:test"
import type { DiskCapacity, SystemStatsRecord } from "../src/types"

mock.module("@lingui/core/macro", () => ({ t: (strings: TemplateStringsArray) => strings[0] }))
mock.module("@lingui/react/macro", () => ({ Trans: () => null, useLingui: () => ({}) }))

const { diskDataFns } = await import("../src/components/routes/system/charts/disk-charts")

const sample = (root: DiskCapacity, flash: DiskCapacity) =>
	({ stats: { ...root, efs: { flash } } }) as unknown as SystemStatsRecord

test("disk charts prefer byte counts, including zero used bytes", () => {
	const record = sample({ disk: [4 << 20, 1536 << 10], d: 0, du: 0 }, { disk: [2 << 20, 0], d: 1, du: 1 })
	expect(diskDataFns.usage(record)).toBe(1536 << 10)
	expect(diskDataFns.usagePercent(record)).toBe(37.5)
	expect(diskDataFns.extraUsage("flash")(record)).toBe(0)
	expect(diskDataFns.extraUsagePercent("flash")(record)).toBe(0)
})

test("older disk samples use GiB fields in both chart modes", () => {
	const record = sample({ d: 4 / 1024, du: 1 / 1024 }, { d: 2, du: 1 })
	expect(diskDataFns.usage(record)).toBe(1 << 20)
	expect(diskDataFns.usagePercent(record)).toBe(25)
	expect(diskDataFns.extraUsage("flash")(record)).toBe(2 ** 30)
	expect(diskDataFns.extraUsagePercent("flash")(record)).toBe(50)
})
