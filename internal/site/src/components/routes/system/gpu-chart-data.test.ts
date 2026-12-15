import { expect, test } from "bun:test"
import { getGpuChartData } from "./gpu-chart-data"

test("retains GPU history through empty samples after an agent restart", () => {
	const g = { gpu0: { n: "Test GPU", u: 13, e: { render: 13 }, p: 0 } }
	expect(getGpuChartData([{ stats: { g } }, { stats: {} }])).toEqual({
		lastGpus: g,
		hasGpuData: true,
		hasGpuEnginesData: true,
		hasGpuPowerData: true,
	})
	expect(getGpuChartData([{ stats: { g } }, { stats: { g: {} } }]).lastGpus).toEqual(g)
})

test("uses the newest usable sample but detects chart features across the range", () => {
	const older = { gpu0: { n: "Test GPU", u: 5, e: { render: 5 }, pp: 3 } }
	const newer = { gpu0: { n: "Test GPU", u: 12 } }
	expect(getGpuChartData([{ stats: { g: older } }, { stats: { g: newer } }])).toEqual({
		lastGpus: newer,
		hasGpuData: true,
		hasGpuEnginesData: true,
		hasGpuPowerData: true,
	})
})

test("does not show GPU charts without GPU data in the loaded range", () => {
	expect(getGpuChartData([{ stats: {} }, { stats: { g: {} } }])).toEqual({
		lastGpus: undefined,
		hasGpuData: false,
		hasGpuEnginesData: false,
		hasGpuPowerData: false,
	})
})
