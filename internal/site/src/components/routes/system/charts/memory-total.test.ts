import { expect, test } from "bun:test"
import { memoryTotalBytes, memoryTotalDomain } from "./memory-total"

const gb = 1024 ** 3

test("missing total stays missing", () => {
	expect(memoryTotalBytes(undefined)).toBeUndefined()
	expect(memoryTotalBytes({})).toBeUndefined()
	expect(memoryTotalBytes({ mem: [] })).toBeUndefined()
})

test("does not turn a missing total into zero", () => {
	expect(memoryTotalBytes({ mem: [Number.NaN] })).toBeUndefined()
	expect(memoryTotalBytes({ m: Number.NaN })).toBeUndefined()
})

test("uses byte total when both fields are present", () => {
	expect(memoryTotalBytes({ mem: [500], m: 16 })).toBe(500)
})

test("keeps an explicit zero byte total", () => {
	expect(memoryTotalBytes({ mem: [0], m: 8 })).toBe(0)
})

test("converts deprecated gigabyte totals", () => {
	expect(memoryTotalBytes({ m: 2 })).toBe(2 * gb)
	expect(memoryTotalBytes({ m: 0 })).toBe(0)
})

test("domain follows the largest total in the window", () => {
	expect(memoryTotalDomain([{ stats: { mem: [8 * gb] } }, { stats: {} }, { stats: { mem: [16 * gb] } }])).toEqual([
		0,
		16 * gb,
	])
})

test("a shorter window recalculates a smaller domain", () => {
	const wide = [{ stats: { mem: [16 * gb] } }, { stats: { mem: [8 * gb] } }]
	const narrow = [{ stats: { mem: [8 * gb] } }]
	expect(memoryTotalDomain(wide)).toEqual([0, 16 * gb])
	expect(memoryTotalDomain(narrow)).toEqual([0, 8 * gb])
})

test("no positive total leaves the domain unset", () => {
	expect(memoryTotalDomain([])).toBeUndefined()
	expect(memoryTotalDomain([{ stats: {} }, { stats: { m: Number.NaN } }])).toBeUndefined()
	expect(memoryTotalDomain([{ stats: { mem: [0] } }])).toBeUndefined()
})
