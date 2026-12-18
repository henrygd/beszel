import { t } from "@lingui/core/macro"
import LineChartDefault from "@/components/charts/line-chart"
import { decimalString, formatNumber, toFixedFloat } from "@/lib/utils"
import type { ChartData, SystemStatsRecord } from "@/types"
import { ChartCard } from "../chart-card"

// Keep each source's color consistent across time ranges.
const powerSources = [
	["dc_in", () => t`DC input`, 220],
	["system", () => t`System estimate`, 160],
	["chip", () => t`Chip`, 30],
	["cpu_gpu_ane", () => t`CPU + GPU + ANE`, 195],
	["cpu", () => t`CPU`, 280],
	["gpu", () => t`GPU`, 340],
	["ane", () => t`Neural Engine`, 65],
	["dram", () => t`Memory (DRAM)`, 118],
] as const

export function formatPower(watts: number) {
	if (watts === 0) return "0 W"
	const digits = watts < 0.01 ? 6 : watts < 10 ? 3 : 2
	return `${decimalString(watts, digits)} W`
}

function formatPowerTick(watts: number) {
	return watts > 0 && watts < 0.01 ? formatPower(watts) : `${formatNumber(toFixedFloat(watts, 3))} W`
}

export function systemPowerPoints(records: SystemStatsRecord[]) {
	const present = new Set<string>()
	for (const { stats } of records) {
		for (const source in stats?.pw) {
			if (Number.isFinite(stats.pw[source])) present.add(source)
		}
	}
	return powerSources
		.filter(([source]) => present.has(source))
		.map(([source, label, hue]) => ({
			label: label(),
			color: `hsl(${hue}, 65%, 52%)`,
			dataKey: ({ stats }: SystemStatsRecord) => {
				const watts = stats?.pw?.[source]
				return Number.isFinite(watts) ? watts : undefined
			},
		}))
}

export function SystemPowerChart({
	chartData,
	grid,
	dataEmpty,
}: {
	chartData: ChartData
	grid: boolean
	dataEmpty: boolean
}) {
	const dataPoints = systemPowerPoints(chartData.systemStats)
	if (dataPoints.length === 0) return null

	return (
		<ChartCard
			empty={dataEmpty}
			grid={grid}
			title={t`System Power`}
			description={t`Average power in watts. DC input is measured at the Mac.`}
			legend
		>
			<LineChartDefault
				chartData={chartData}
				dataPoints={dataPoints}
				legend
				interactiveLegend
				tickFormatter={formatPowerTick}
				contentFormatter={({ value }) => formatPower(value)}
			/>
		</ChartCard>
	)
}
