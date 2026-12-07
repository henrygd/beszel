import { expect, mock, test } from "bun:test"
import type { ContainerStatsRecord, PveGuestStats } from "../src/types"

// chart-data imports modules that need the lingui macro transform; stub them for this pure-logic test
mock.module("../src/lib/api", () => ({ getPbTimestamp: () => "", pb: {} }))
mock.module("../src/lib/utils", () => ({ chartTimeData: {} }))
const { appendRealtimePoint, makeContainerPoint, makePvePoint } = await import("../src/components/routes/system/chart-data")

const stats = [{ n: "web", c: 1, m: 2, b: [0, 0], d: [0, 0] }] as unknown as ContainerStatsRecord["stats"]
const guests = [{ i: 100, n: "vm1", c: 1, m: 2, b: [0, 0], d: [0, 0] }] as unknown as PveGuestStats[]

test("container series keeps advancing when no containers are reported", () => {
	const prev = [makeContainerPoint(1000, stats)]
	const next = appendRealtimePoint(prev, null, () => makeContainerPoint(2000, []), 1000, 60)
	expect(next.length).toBe(2)
	expect(next[1].created).toBe(2000)
	expect(next[1].web).toBeUndefined()
})

test("pve series keeps advancing when no guests are reported", () => {
	const prev = [makePvePoint(1000, guests)]
	const next = appendRealtimePoint(prev, null, () => makePvePoint(2000, []), 1000, 60)
	expect(next.length).toBe(2)
	expect(next[1].created).toBe(2000)
	expect(prev[0]["vm1 (100)"]).toBeDefined()
	expect(next[1]["vm1 (100)"]).toBeUndefined()
})

test("empty series stays empty until data appears", () => {
	const prev: ReturnType<typeof makeContainerPoint>[] = []
	expect(appendRealtimePoint(prev, null, () => makeContainerPoint(1000, []), 1000, 60)).toBe(prev)
})

test("appends a real point", () => {
	const prev = [makeContainerPoint(1000, stats)]
	const next = appendRealtimePoint(prev, makeContainerPoint(2000, stats), () => makeContainerPoint(2000, []), 1000, 60)
	expect(next.length).toBe(2)
	expect(next[1].web).toBeDefined()
})
