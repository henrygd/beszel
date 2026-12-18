import { afterEach, beforeEach, describe, expect, mock, setSystemTime, test } from "bun:test"
import type { UserSettings } from "../src/types"

// lib/api needs a browser and the lingui macro transform, and stores only uses pb for the auth record
mock.module("../src/lib/api", () => ({
	pb: { authStore: { isValid: false, record: null } },
	queueUserSettings: mock(),
	sendInBatches: mock(),
}))

// The Bun test runner doesn't transform Lingui macros.
const t = (value: string | TemplateStringsArray | { message: string }) =>
	typeof value === "string" ? value : "message" in value ? value.message : value[0]
mock.module("@lingui/core/macro", () => ({
	t,
	plural: (_count: number, forms: { other: string }) => forms.other,
}))
mock.module("@lingui/react/macro", () => ({
	Trans: ({ children }: { children?: unknown }) => children,
	useLingui: () => ({ t }),
}))

const { $chartTime, $userSettings, defaultChartTime, getUserChartTime, hydrateUserSettings } = await import(
	"../src/lib/stores"
)
const { getChartSnapshot } = await import("../src/components/charts/chart-snapshot")

describe("chart time from user settings", () => {
	beforeEach(() => {
		$chartTime.set(defaultChartTime)
	})

	test("hydration uses the stored chart time", () => {
		hydrateUserSettings({ chartTime: "24h", emails: [] } as UserSettings)
		expect($chartTime.get()).toBe("24h")
	})

	test("hydration falls back to the default when settings have no chart time", () => {
		$chartTime.set("24h")
		hydrateUserSettings({ emails: [] } as UserSettings)
		expect($chartTime.get()).toBe(defaultChartTime)
		expect(getUserChartTime()).toBe(defaultChartTime)
	})

	test("hydration falls back to the default when the stored chart time is empty", () => {
		$chartTime.set("24h")
		hydrateUserSettings({ chartTime: "", emails: [] } as unknown as UserSettings)
		expect($chartTime.get()).toBe(defaultChartTime)
		expect(getUserChartTime()).toBe(defaultChartTime)
	})

	test("other settings writes don't change the active chart time", () => {
		$chartTime.set("12h")
		$userSettings.set({ chartTime: "24h", emails: [], grid: true } as UserSettings)
		$userSettings.setKey("chartTime", "7d")
		expect($chartTime.get()).toBe("12h")
	})
})

describe("displayed chart snapshot", () => {
	const start = Date.UTC(2026, 0, 1)
	const sample = { created: start - 5_000, networkIn: 5, networkOut: 10 }
	const networkIn = () => ({ label: "In", color: 1, dataKey: (row: typeof sample) => row.networkIn })
	const networkOut = () => ({ label: "Out", color: 2, dataKey: (row: typeof sample) => row.networkOut })

	afterEach(() => setSystemTime(null))

	test("visible charts advance with unchanged samples at the shared axis cache boundary", () => {
		setSystemTime(start)
		const input = { data: [sample], points: [networkIn()], maxToggled: false, chartTime: "1m" as const }
		const first = getChartSnapshot(null, input, true)
		const sibling = getChartSnapshot(null, input, true)
		expect(first.axis).toMatchObject({ props: { domain: [start + 500 - 60_000, start + 500] } })
		expect(sibling.axis).toBe(first.axis)

		setSystemTime(start + 1_499)
		expect(getChartSnapshot(first, input, true).axis).toBe(first.axis)

		setSystemTime(start + 1_500)
		const advanced = getChartSnapshot(first, input, true)
		expect(advanced.data).toBe(first.data)
		expect(advanced.axis).toMatchObject({ props: { domain: [start + 2_000 - 60_000, start + 2_000] } })
		expect(getChartSnapshot(sibling, input, true).axis).toBe(advanced.axis)
	})

	test("the first samples can prime an empty chart before it has an observed plot", () => {
		setSystemTime(start)
		const input = { data: [sample], points: [networkIn()], maxToggled: false, chartTime: "24h" as const }
		const empty = getChartSnapshot(null, { ...input, data: [] }, false)
		expect(empty.axis).toBeNull()
		const primed = getChartSnapshot(empty, input, false)
		expect(primed.data).toBe(input.data)
		expect(primed.points).toBe(input.points)
		expect(primed.axis).toMatchObject({ props: { domain: [start + 500 - 86_400_000, start + 500] } })
	})

	test("offscreen charts keep their plotted snapshot until the next visible render", () => {
		setSystemTime(start)
		const input = {
			data: [sample],
			points: [networkIn(), { ...networkOut(), yAxisId: "right" as const }],
			maxToggled: false,
			chartTime: "1h" as const,
		}
		const visible = getChartSnapshot(null, input, true)
		const sibling = getChartSnapshot(null, input, true)

		setSystemTime(start + 60_000)
		const updated = {
			data: [...input.data, { ...sample, created: start + 60_000 }],
			points: [networkOut(), networkIn()],
			maxToggled: true,
			chartTime: "12h" as const,
		}
		const siblingAdvanced = getChartSnapshot(sibling, { ...input, data: updated.data }, true)
		expect(siblingAdvanced.axis).not.toBe(visible.axis)
		const frozen = getChartSnapshot(visible, updated, false)
		expect(frozen).toBe(visible)

		setSystemTime(start + 60_100)
		const resumed = getChartSnapshot(frozen, updated, true)
		expect(resumed.data).toBe(updated.data)
		expect(resumed.points).toBe(updated.points)
		expect(resumed.maxToggled).toBe(true)
		expect(resumed.axis).toMatchObject({ props: { domain: [start + 60_600 - 43_200_000, start + 60_600] } })
	})

	test("samples before the axis start are clipped so they can't set the y-axis scale", () => {
		setSystemTime(start)
		// A full 100-point cache with a spike 89 minutes ago (outside the 1h axis)
		const data = Array.from({ length: 100 }, (_, i) => ({
			created: start - (99 - i) * 60_000,
			networkIn: i === 10 ? 500 : 5,
			networkOut: 10,
		}))
		const input = { data, points: [networkIn()], maxToggled: false, chartTime: "1h" as const }
		const snapshot = getChartSnapshot(null, input, true)
		// the 1h axis may be cached by an earlier test, so read its start instead of assuming it
		const [axisStart] = (snapshot.axis?.props as { domain: [number, number] }).domain
		expect(snapshot.data[0].created).toBeLessThan(axisStart)
		expect(snapshot.data[1].created).toBeGreaterThanOrEqual(axisStart)
		expect(snapshot.data.at(-1)).toBe(data.at(-1))
		expect(snapshot.data.some((row) => row.networkIn === 500)).toBe(false)
		expect(data).toHaveLength(100)
		// unchanged inputs keep the same clipped array for memoized charts
		expect(getChartSnapshot(snapshot, input, true).data).toBe(snapshot.data)
	})

	test("visible snapshots use recreated inline series immediately and reuse the displayed axis", () => {
		setSystemTime(start)
		const input = { data: [sample], maxToggled: false, chartTime: "30d" as const }
		const initialPoints = [networkIn(), networkOut()]
		const initial = getChartSnapshot(null, { ...input, points: initialPoints }, true)
		const recreatedPoints = [networkIn(), networkOut()]
		const next = getChartSnapshot(initial, { ...input, points: recreatedPoints }, true)
		expect(next.points).toBe(recreatedPoints)
		expect(next.data).toBe(initial.data)
		expect(next.axis).toBe(initial.axis)
	})
})
