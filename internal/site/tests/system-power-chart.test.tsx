import { describe, expect, mock, test } from "bun:test"
import { i18n } from "@lingui/core"
import { renderToStaticMarkup } from "react-dom/server"
import type { ChartData, SystemStatsRecord } from "@/types"

mock.module("@lingui/core/macro", () => ({ t: (strings: TemplateStringsArray) => strings[0] }))

const { formatPower, SystemPowerChart, systemPowerPoints } = await import(
	"../src/components/routes/system/charts/system-power-chart"
)
const { ChartLegendContent } = await import("../src/components/ui/chart")

function record(pw?: Record<string, number>): SystemStatsRecord {
	return {
		id: "sample",
		collectionId: "stats",
		collectionName: "system_stats",
		created: 1,
		system: "test",
		stats: { cpu: 0, mp: 0, d: 0, du: 0, dp: 0, pw },
	}
}

function render(records: SystemStatsRecord[]) {
	const chartData: ChartData = {
		agentVersion: { major: 0, minor: 21, patch: 2 },
		chartTime: "1h",
		orientation: "left",
		systemStats: records,
		containerData: [],
	}
	return renderToStaticMarkup(<SystemPowerChart chartData={chartData} grid={false} dataEmpty={!records.length} />)
}

describe("system power chart", () => {
	test("hides the chart without measurements and renders for a zero reading", () => {
		expect(render([])).toBe("")
		expect(render([record(), record({})])).toBe("")
		expect(render([record({ ane: 0 }), record()])).toContain("System Power")
	})

	test("uses sources across the selected range and leaves gaps in incomplete data", () => {
		const history = [record({ dc_in: 2.449468, ane: 0 }), record({ system: 2.214368, cpu: 0.054275 }), record()]
		const points = systemPowerPoints(history)
		expect(points.map(({ label }) => label)).toEqual(["DC input", "System estimate", "CPU", "Neural Engine"])
		expect(history.map(points[0].dataKey)).toEqual([2.449468, undefined, undefined])
		expect(history.map(points[3].dataKey)).toEqual([0, undefined, undefined])
	})

	test("puts extra series in an interactive menu on narrow charts", () => {
		const payload = ["DC input", "System estimate", "Chip", "CPU", "GPU", "Neural Engine", "Memory (DRAM)"].map(
			(value) => ({ value })
		)
		const html = renderToStaticMarkup(
			<ChartLegendContent chartWidth={390} payload={payload} onSeriesToggle={() => {}} />
		)
		expect(html.match(/aria-pressed=/g)).toHaveLength(5)
		expect(html).toContain('aria-haspopup="menu"')
		expect(html).toContain(">+2</button>")
	})

	test("formats watts without rounding sub-watt readings to zero", () => {
		const originalLocale = i18n.locale
		try {
			i18n.activate("en")
			expect(formatPower(0)).toBe("0 W")
			expect(formatPower(2.449468)).toBe("2.449 W")
			expect(formatPower(0.000599)).toBe("0.000599 W")
			expect(formatPower(24.585606)).toBe("24.59 W")
			i18n.activate("pl")
			expect(formatPower(2.449468)).toBe("2,449 W")
		} finally {
			i18n.activate(originalLocale || "en")
		}
	})
})
