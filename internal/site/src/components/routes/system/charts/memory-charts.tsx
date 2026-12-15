import { t } from "@lingui/core/macro"
import AreaChartDefault from "@/components/charts/area-chart"
import { useContainerDataPoints } from "@/components/charts/hooks"
import { Unit } from "@/lib/enums"
import { $containerFilter } from "@/lib/stores"
import type { ChartConfig } from "@/components/ui/chart"
import type { ChartData, SystemStatsRecord } from "@/types"
import { ChartCard, ContainerFilterBar, SelectAvgMax } from "../chart-card"
import { dockerOrPodman } from "../chart-data"
import { decimalString, formatBytes, toFixedFloat } from "@/lib/utils"
import { memoryTotalBytes, memoryTotalDomain } from "./memory-total"

/**
 * Converts deprecated GB memory values from records before 0.21.1 to bytes.
 * TODO: remove when the deprecated fields are removed. Also needed for realtime data from
 * agents < 0.21.1, which is not migrated by the hub, and for stored records (kept up to 30 days).
 */
const gbToBytes = (gb?: number) => (gb === undefined ? undefined : gb * 1024 ** 3)

const tickFormatter = (value: number) => {
	const { value: convertedValue, unit } = formatBytes(value, false, Unit.Bytes)
	return `${toFixedFloat(convertedValue, convertedValue >= 10 ? 0 : 1)} ${unit}`
}

const contentFormatter = ({ value }: { value: number }) => {
	const { value: convertedValue, unit } = formatBytes(value, false, Unit.Bytes)
	return `${decimalString(convertedValue, convertedValue >= 100 ? 1 : 2)} ${unit}`
}

export function MemoryChart({
	chartData,
	grid,
	dataEmpty,
	showMax,
	isLongerChart,
	maxValues,
}: {
	chartData: ChartData
	grid: boolean
	dataEmpty: boolean
	showMax: boolean
	isLongerChart: boolean
	maxValues: boolean
}) {
	const maxValSelect = isLongerChart ? <SelectAvgMax max={maxValues} /> : null
	const totalDomain = memoryTotalDomain(chartData.systemStats)
	const hasZfsArc = chartData.systemStats.some((record) => record.stats?.mem?.[3] || record.stats?.mz)

	return (
		<ChartCard
			empty={dataEmpty}
			grid={grid}
			title={t`Memory Usage`}
			description={t`Precise utilization at the recorded time`}
			cornerEl={maxValSelect}
			legend={true}
		>
			<AreaChartDefault
				chartData={chartData}
				legend={true}
				domain={totalDomain}
				autoYDomain={!totalDomain}
				itemSorter={(a, b) => a.order - b.order}
				maxToggled={showMax}
				showTotal={true}
				tickFormatter={tickFormatter}
				contentFormatter={contentFormatter}
				dataPoints={[
					{
						label: t`Used`,
						dataKey: ({ stats }) =>
							showMax ? (stats?.memm ?? gbToBytes(stats?.mm)) : (stats?.mem?.[1] ?? gbToBytes(stats?.mu)),
						color: 2,
						opacity: 0.4,
						stackId: "1",
						order: 3,
					},
					...(hasZfsArc
						? [
								{
									label: "ZFS ARC",
									// undefined when zero to keep ZFS ARC out of the tooltip
									dataKey: ({ stats }: SystemStatsRecord) =>
										showMax ? null : (stats?.mem?.[3] ?? gbToBytes(stats?.mz)) || undefined,
									color: "hsla(175 60% 45% / 0.8)",
									opacity: 0.5,
									stackId: "1",
									order: 2,
								},
							]
						: []),
					{
						label: t`Cache / Buffers`,
						dataKey: ({ stats }) => (showMax ? null : (stats?.mem?.[2] ?? gbToBytes(stats?.mb))),
						color: "hsla(160 60% 45% / 0.5)",
						opacity: 0.4,
						stackId: "1",
						order: 1,
					},
					{
						label: t`Total`,
						dataKey: ({ stats }) => memoryTotalBytes(stats),
						color: 1,
						opacity: 0,
						strokeDasharray: "4 3",
						excludeFromTotal: true,
						order: 4,
					},
				]}
			/>
		</ChartCard>
	)
}

export function ContainerMemoryChart({
	chartData,
	grid,
	dataEmpty,
	isPodman,
	memoryConfig,
	customData = chartData.containerData,
	filterStore = $containerFilter,
	title,
	description,
}: {
	chartData: ChartData
	grid: boolean
	dataEmpty: boolean
	isPodman: boolean
	memoryConfig: ChartConfig
	/** series data, defaults to container data */
	customData?: ChartData["containerData"]
	/** filter store, defaults to the container filter */
	filterStore?: typeof $containerFilter
	title?: string
	description?: string
}) {
	const { dataPoints, filteredKeys } = useContainerDataPoints(
		memoryConfig,
		(key, data) => data[key]?.m ?? null,
		filterStore
	)

	return (
		<ChartCard
			empty={dataEmpty}
			grid={grid}
			title={title ?? dockerOrPodman(t`Docker Memory Usage`, isPodman)}
			description={description ?? t`Memory usage of containers`}
			cornerEl={<ContainerFilterBar chartConfig={memoryConfig} store={filterStore} />}
			legend={true}
		>
			<AreaChartDefault
				chartData={chartData}
				customData={customData}
				legend={true}
				dataPoints={dataPoints}
				tickFormatter={(val) => {
					const { value, unit } = formatBytes(val, false, Unit.Bytes, true)
					return `${toFixedFloat(value, value >= 10 ? 0 : 1)} ${unit}`
				}}
				contentFormatter={(item) => {
					const { value, unit } = formatBytes(item.value, false, Unit.Bytes, true)
					return `${decimalString(value)} ${unit}`
				}}
				showTotal={true}
				reverseStackOrder={true}
				hiddenKeys={filteredKeys}
				truncate={true}
				itemSorter={(a, b) => b.value - a.value}
			/>
		</ChartCard>
	)
}

export function SwapChart({
	chartData,
	grid,
	dataEmpty,
	systemStats,
}: {
	chartData: ChartData
	grid: boolean
	dataEmpty: boolean
	systemStats: SystemStatsRecord[]
}) {
	// const userSettings = useStore($userSettings)

	const lastStats = systemStats.at(-1)?.stats
	const hasSwapData = (lastStats?.swap?.[1] ?? gbToBytes(lastStats?.su) ?? 0) > 0
	if (!hasSwapData) {
		return null
	}
	const totalSwap = lastStats?.swap?.[0] ?? gbToBytes(lastStats?.s) ?? 0
	return (
		<ChartCard empty={dataEmpty} grid={grid} title={t`Swap Usage`} description={t`Swap space used by the system`}>
			<AreaChartDefault
				chartData={chartData}
				domain={[0, totalSwap]}
				contentFormatter={contentFormatter}
				tickFormatter={tickFormatter}
				dataPoints={[
					{
						label: t`Used`,
						dataKey: ({ stats }) => stats?.swap?.[1] ?? gbToBytes(stats?.su),
						color: 2,
						opacity: 0.4,
					},
				]}
			></AreaChartDefault>
		</ChartCard>
	)
}
