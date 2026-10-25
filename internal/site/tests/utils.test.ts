import { afterAll, describe, expect, mock, test } from "bun:test"

mock.module("@lingui/core/macro", () => ({
	t: (strings: any) => (typeof strings === "string" ? strings : strings?.[0] ?? ""),
	plural: (count: number, forms: any) => forms.other ?? "",
}))

const { i18n } = await import("@lingui/core")
const {
	debounceByKey,
	formatBytes,
	formatCompactCount,
	formatMemory,
	formatMicroseconds,
	formatRelativeTime,
	formatTimeUnit,
	gbToBytes,
	secondsToUptimeString,
	supportsMonitorOptions,
} = await import("../src/lib/utils")
const { Unit } = await import("../src/lib/enums")

describe("formatCompactCount", () => {
	test("rounds to the nearest value instead of up", () => {
		const previousLocale = i18n.locale
		i18n.loadAndActivate({ locale: "en", messages: {} })
		try {
			expect(formatCompactCount(0)).toBe("0")
			expect(formatCompactCount(850)).toBe("850")
			expect(formatCompactCount(10_001)).toBe("10K")
			expect(formatCompactCount(999_999)).toBe("1M")
			expect(formatCompactCount(10_020_000)).toBe("10M")
			expect(formatCompactCount(1_234_567_890)).toBe("1.2B")
			expect(formatCompactCount(Number.NaN)).toBe("-")
		} finally {
			if (previousLocale) {
				i18n.loadAndActivate({ locale: previousLocale, messages: {} })
			}
		}
	})
})

describe("time formatting locale", () => {
	const previousLocale = i18n.locale
	afterAll(() => {
		if (previousLocale) {
			i18n.loadAndActivate({ locale: previousLocale, messages: {} })
		}
	})

	test("uses Traditional Chinese for zh and Simplified for zh-CN", () => {
		i18n.loadAndActivate({ locale: "zh", messages: {} })
		expect(formatTimeUnit(1, "hour")).toContain("小時")
		expect(formatRelativeTime(7200)).toContain("小時")
		i18n.loadAndActivate({ locale: "zh-CN", messages: {} })
		expect(formatTimeUnit(1, "hour")).toContain("小时")
		expect(formatRelativeTime(7200)).toContain("小时")
	})
})

describe("secondsToUptimeString", () => {
	test("rounds down to whole minutes, hours or days", () => {
		const previousLocale = i18n.locale
		i18n.loadAndActivate({ locale: "en", messages: {} })
		try {
			expect(secondsToUptimeString(59)).toBe("0 minutes")
			expect(secondsToUptimeString(119)).toBe("1 minute")
			expect(secondsToUptimeString(3600)).toBe("1 hour")
			expect(secondsToUptimeString(359_999)).toBe("99 hours")
			expect(secondsToUptimeString(360_000)).toBe("4 days")
			expect(secondsToUptimeString(1234 * 86_400)).toBe("1,234 days")
			i18n.loadAndActivate({ locale: "ru", messages: {} })
			expect(secondsToUptimeString(7200)).toBe("2 часа")
		} finally {
			if (previousLocale) {
				i18n.loadAndActivate({ locale: previousLocale, messages: {} })
			}
		}
	})
})

describe("formatMicroseconds", () => {
	test("formats with fixedDigits = true (default)", () => {
		expect(formatMicroseconds(500)).toBe("500μs")
		expect(formatMicroseconds(6000)).toBe("6.00ms")
		expect(formatMicroseconds(6500)).toBe("6.50ms")
		expect(formatMicroseconds(12000)).toBe("12.0ms")
		expect(formatMicroseconds(12500)).toBe("12.5ms")
		expect(formatMicroseconds(1_000_000)).toBe("1.00s")
		expect(formatMicroseconds(1_500_000)).toBe("1.50s")
		expect(formatMicroseconds(12_000_000)).toBe("12.0s")
	})

	test("moves to the next unit when rounding reaches it", () => {
		expect(formatMicroseconds(999_960)).toBe("1.00s")
		expect(formatMicroseconds(999_999)).toBe("1.00s")
		expect(formatMicroseconds(999_940)).toBe("999.9ms")
		expect(formatMicroseconds(9_996)).toBe("10.0ms")
		expect(formatMicroseconds(9_990)).toBe("9.99ms")
		expect(formatMicroseconds(9_996_000)).toBe("10.0s")
		expect(formatMicroseconds(999_999, false)).toBe("1s")
		expect(formatMicroseconds(9_996, false)).toBe("10ms")
		expect(formatMicroseconds(9_995)).toBe("10.0ms")
		expect(formatMicroseconds(999_950)).toBe("1.00s")
		expect(formatMicroseconds(9_995_000)).toBe("10.0s")
	})

	test("formats with fixedDigits = false (used for chart y-axis ticks)", () => {
		expect(formatMicroseconds(500, false)).toBe("500μs")
		expect(formatMicroseconds(500.5, false)).toBe("500.5μs")
		expect(formatMicroseconds(6000, false)).toBe("6ms")
		expect(formatMicroseconds(6200, false)).toBe("6.2ms")
		expect(formatMicroseconds(6500, false)).toBe("6.5ms")
		expect(formatMicroseconds(6750, false)).toBe("6.75ms")
		expect(formatMicroseconds(7000, false)).toBe("7ms")
		expect(formatMicroseconds(12000, false)).toBe("12ms")
		expect(formatMicroseconds(12500, false)).toBe("12.5ms")
		expect(formatMicroseconds(1_000_000, false)).toBe("1s")
		expect(formatMicroseconds(1_500_000, false)).toBe("1.5s")
		expect(formatMicroseconds(12_000_000, false)).toBe("12s")
	})

	test("prevents duplicate tick values for intermediate intervals (#2373)", () => {
		const tickInputs = [6000, 6200, 6400, 6600, 6800, 7000]
		const formattedTicks = tickInputs.map((val) => formatMicroseconds(val, false))
		expect(formattedTicks).toEqual(["6ms", "6.2ms", "6.4ms", "6.6ms", "6.8ms", "7ms"])
		// Verify all formatted ticks are unique
		const uniqueTicks = new Set(formattedTicks)
		expect(uniqueTicks.size).toBe(tickInputs.length)
	})

	test("handles invalid / non-finite values", () => {
		expect(formatMicroseconds(Number.NaN)).toBe("-")
		expect(formatMicroseconds(Number.POSITIVE_INFINITY)).toBe("-")
		expect(formatMicroseconds(Number.NEGATIVE_INFINITY)).toBe("-")
	})
})

describe("supportsMonitorOptions", () => {
	test("requires agent 0.22.0", () => {
		const supports = (v?: string) =>
			supportsMonitorOptions({ info: { v } } as Parameters<typeof supportsMonitorOptions>[0])
		expect(supports("0.21.2")).toBe(false)
		expect(supports("0.22.0")).toBe(true)
		expect(supports("0.22.0-beta.1")).toBe(true)
		expect(supports(undefined)).toBe(false)
	})
})

describe("debounceByKey", () => {
	const wait = (ms: number) => new Promise((r) => setTimeout(r, ms))

	test("calls for different keys within the wait are all delivered", async () => {
		const calls: string[] = []
		const send = debounceByKey((name: string) => calls.push(name), 20)
		send("CPU", "CPU")
		send("Memory", "Memory")
		await wait(60)
		expect(calls).toEqual(["CPU", "Memory"])
	})

	test("repeated calls for the same key keep only the last", async () => {
		const calls: number[] = []
		const send = debounceByKey((value: number) => calls.push(value), 20)
		send("CPU", 80)
		send("CPU", 90)
		await wait(60)
		expect(calls).toEqual([90])
	})
})

describe("formatBytes", () => {
	test("bytes use decimal divisors and labels", () => {
		expect(formatBytes(50)).toEqual({ value: 50, unit: "B" })
		expect(formatBytes(1000)).toEqual({ value: 1, unit: "KB" })
		expect(formatBytes(1000 ** 2)).toEqual({ value: 1, unit: "MB" })
		expect(formatBytes(1000 ** 3)).toEqual({ value: 1, unit: "GB" })
		expect(formatBytes(2 * 1000 ** 4)).toEqual({ value: 2, unit: "TB" })
		expect(formatBytes(125_000_000, true)).toEqual({ value: 125, unit: "MB/s" })
	})

	test("stored megabytes are converted from binary", () => {
		expect(formatBytes(1, false, Unit.Bytes, true)).toEqual({ value: 1.048576, unit: "MB" })
	})

	test("bits use decimal divisors and labels", () => {
		expect(formatBytes(125, true, Unit.Bits)).toEqual({ value: 1, unit: "Kbps" })
		expect(formatBytes(125_000_000, false, Unit.Bits)).toEqual({ value: 1, unit: "Gb" })
	})
})

describe("formatMemory", () => {
	test("uses binary divisors and labels", () => {
		expect(formatMemory(50)).toEqual({ value: 50, unit: "B" })
		expect(formatMemory(1024)).toEqual({ value: 1, unit: "KiB" })
		expect(formatMemory(1024 ** 2)).toEqual({ value: 1, unit: "MiB" })
		expect(formatMemory(16 * 1024 ** 3)).toEqual({ value: 16, unit: "GiB" })
		expect(formatMemory(1024 ** 4)).toEqual({ value: 1, unit: "TiB" })
		expect(formatMemory(512, true)).toEqual({ value: 512, unit: "MiB" })
	})
})

describe("gbToBytes", () => {
	test("preserves missing values and zero for legacy capacity fallbacks", () => {
		expect(gbToBytes(undefined)).toBeUndefined()
		expect(gbToBytes(0)).toBe(0)
	})
	test("converts GiB capacities without rounding small disks or memory", () => {
		expect(gbToBytes(2)).toBe(2 * 1024 ** 3)
		expect(gbToBytes(4 / 1024)).toBe(4 * 1024 ** 2)
		expect(gbToBytes(512 / 1024 ** 3)).toBe(512)
	})
})
