import { t } from "@lingui/core/macro"
import AreaChartDefault from "@/components/charts/area-chart"
import { useContainerDataPoints } from "@/components/charts/hooks"
import { $containerFilter, $userSettings } from "@/lib/stores"
import { decimalString, toFixedFloat } from "@/lib/utils"
import type { ChartConfig } from "@/components/ui/chart"
import type { ChartData } from "@/types"
import CpuCoresSheet from "../cpu-sheet"
import { ChartCard, ContainerFilterBar, SelectAvgMax } from "../chart-card"
import { dockerOrPodman } from "../chart-data"
import { useStore } from "@nanostores/react"

export function CpuChart({
	chartData,
	grid,
	dataEmpty,
	showMax,
	isLongerChart,
	maxValues,
	cpuMhz,
}: {
	chartData: ChartData
	grid: boolean
	dataEmpty: boolean
	showMax: boolean
	isLongerChart: boolean
	maxValues: boolean
	cpuMhz?: number
}) {
	const cpuFixed = useStore($userSettings).cpuFixed
	const maxValSelect = isLongerChart ? <SelectAvgMax max={maxValues} /> : null

	return (
		<ChartCard
			empty={dataEmpty}
			grid={grid}
			title={t`CPU Usage`}
			description={t`Average system-wide CPU utilization`}
			cornerEl={
				<div className="flex gap-2">
					{maxValSelect}
					<CpuCoresSheet
						chartData={chartData}
						dataEmpty={dataEmpty}
						grid={grid}
						maxValues={maxValues}
						cpuFixed={cpuFixed}
						cpuMhz={cpuMhz}
					/>
				</div>
			}
		>
			<AreaChartDefault
				chartData={chartData}
				maxToggled={showMax}
				dataPoints={[
					{
						label: t`CPU Usage`,
						dataKey: ({ stats }) => (showMax ? stats?.cpum : stats?.cpu),
						color: 1,
						opacity: 0.4,
					},
				]}
				tickFormatter={(val) => `${toFixedFloat(val, 2)}%`}
				contentFormatter={({ value }) => `${decimalString(value)}%`}
				domain={cpuFixed ? [0, 100] : undefined}
			/>
		</ChartCard>
	)
}

export function ContainerCpuChart({
	chartData,
	grid,
	dataEmpty,
	isPodman,
	cpuConfig,
	customData = chartData.containerData,
	filterStore = $containerFilter,
	title,
	description,
}: {
	chartData: ChartData
	grid: boolean
	dataEmpty: boolean
	isPodman: boolean
	cpuConfig: ChartConfig
	/** series data, defaults to container data */
	customData?: ChartData["containerData"]
	/** filter store, defaults to the container filter */
	filterStore?: typeof $containerFilter
	title?: string
	description?: string
}) {
	const { dataPoints, filteredKeys } = useContainerDataPoints(
		cpuConfig,
		(key, data) => data[key]?.c ?? null,
		filterStore
	)

	return (
		<ChartCard
			empty={dataEmpty}
			grid={grid}
			title={title ?? dockerOrPodman(t`Docker CPU Usage`, isPodman)}
			description={description ?? t`Average CPU utilization of containers`}
			cornerEl={<ContainerFilterBar chartConfig={cpuConfig} store={filterStore} />}
		>
			<AreaChartDefault
				chartData={chartData}
				customData={customData}
				dataPoints={dataPoints}
				tickFormatter={(val) => `${toFixedFloat(val, 2)}%`}
				contentFormatter={({ value }) => `${decimalString(value)}%`}
				showTotal={true}
				reverseStackOrder={true}
				reverseLegend={true}
				hiddenKeys={filteredKeys}
				truncate={true}
				itemSorter={(a, b) => b.value - a.value}
			/>
		</ChartCard>
	)
}
