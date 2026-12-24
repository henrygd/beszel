import { t } from "@lingui/core/macro"
import { useStore } from "@nanostores/react"
import { useState } from "react"
import AreaChartDefault from "@/components/charts/area-chart"
import { useContainerDataPoints } from "@/components/charts/hooks"
import { Unit } from "@/lib/enums"
import { $containerFilter, $userSettings } from "@/lib/stores"
import type { ChartConfig } from "@/components/ui/chart"
import type { ChartData, SystemStatsRecord } from "@/types"
import { ChartCard, ContainerFilterBar, SelectAvgMax } from "../chart-card"
import { dockerOrPodman } from "../chart-data"
import { decimalString, formatBytes, toFixedFloat } from "@/lib/utils"
import SwapSheet from "../swap-sheet"
import type { SystemData } from "../use-system-data"
import { percentContentFormatter, percentTickFormatter, toPercent, usePercentUsage } from "./usage-percent"

/**
 * Converts deprecated GB memory values from records before 0.21.1 to bytes.
 * TODO: remove when the deprecated fields are removed. Also needed for realtime data from
 * agents < 0.21.1, which is not migrated by the hub, and for stored records (kept up to 30 days).
 */
const gbToBytes = (gb?: number) => (gb === undefined ? undefined : gb * 1024 ** 3)

const memTotal = (stats?: SystemStatsRecord["stats"]) => stats?.mem?.[0] ?? gbToBytes(stats?.m)
const swapTotal = (stats?: SystemStatsRecord["stats"]) => stats?.swap?.[0] ?? gbToBytes(stats?.s)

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
	const percent = usePercentUsage()
	const totalMem = memTotal(chartData.systemStats.at(-1)?.stats) ?? 0
	// each record is divided by its own total, as the total can change over time (e.g. a resized VM)
	const value = (stats: SystemStatsRecord["stats"], bytes: number | null | undefined) =>
		percent ? toPercent(bytes, memTotal(stats)) : bytes
	const hasZfsArc = chartData.systemStats.some((record) => record.stats?.mem?.[3] || record.stats?.mz)

	return (
		<ChartCard
			empty={dataEmpty}
			grid={grid}
			title={t`Memory Usage`}
			description={t`Precise utilization at the recorded time`}
			cornerEl={maxValSelect}
		>
			<AreaChartDefault
				// remount when the unit changes, as the chart memoizes its series without their dataKey
				key={percent ? "percent" : "bytes"}
				chartData={chartData}
				domain={[0, percent ? 100 : totalMem]}
				itemSorter={(a, b) => a.order - b.order}
				maxToggled={showMax}
				showTotal={true}
				tickFormatter={percent ? percentTickFormatter : tickFormatter}
				contentFormatter={percent ? percentContentFormatter : contentFormatter}
				dataPoints={[
					{
						label: t`Used`,
						dataKey: ({ stats }) =>
							value(stats, showMax ? (stats?.memm ?? gbToBytes(stats?.mm)) : (stats?.mem?.[1] ?? gbToBytes(stats?.mu))),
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
										showMax ? null : value(stats, (stats?.mem?.[3] ?? gbToBytes(stats?.mz)) || undefined),
									color: "hsla(175 60% 45% / 0.8)",
									opacity: 0.5,
									stackId: "1",
									order: 2,
								},
							]
						: []),
					{
						label: t`Cache / Buffers`,
						dataKey: ({ stats }) => (showMax ? null : value(stats, stats?.mem?.[2] ?? gbToBytes(stats?.mb))),
						color: "hsla(160 60% 45% / 0.5)",
						opacity: 0.4,
						stackId: "1",
						order: 1,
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
		>
			<AreaChartDefault
				chartData={chartData}
				customData={customData}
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
				reverseLegend={true}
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
	systemData,
}: {
	chartData: ChartData
	grid: boolean
	dataEmpty: boolean
	systemData?: SystemData
}) {
	const [sheetOpen, setSheetOpen] = useState(false)
	const showAlways = useStore($userSettings, { keys: ["swapChart"] }).swapChart === "always"
	const percent = usePercentUsage()
	const totalSwap = swapTotal(chartData.systemStats.at(-1)?.stats) ?? 0
	// Many systems have swap configured but never use it, so by default the chart only
	// shows if swap was used in the chart range. Never show it without swap configured.
	const visible =
		totalSwap > 0 &&
		(showAlways || chartData.systemStats.some(({ stats }) => (stats?.swap?.[1] ?? gbToBytes(stats?.su) ?? 0) > 0))
	// stay mounted while the sheet is open, as the selected time range may have no data
	if (!visible && !sheetOpen) {
		return null
	}
	const cornerEl = systemData ? <SwapSheet systemData={systemData} open={sheetOpen} setOpen={setSheetOpen} /> : null
	return (
		<ChartCard
			empty={dataEmpty}
			grid={grid}
			title={t`Swap Usage`}
			description={t`Swap space used by the system`}
			cornerEl={cornerEl}
		>
			<AreaChartDefault
				// remount when the unit changes, as the chart memoizes its series without their dataKey
				key={percent ? "percent" : "bytes"}
				chartData={chartData}
				domain={[0, percent ? 100 : totalSwap]}
				contentFormatter={percent ? percentContentFormatter : contentFormatter}
				tickFormatter={percent ? percentTickFormatter : tickFormatter}
				dataPoints={[
					{
						label: t`Used`,
						// su is omitted when zero in records before 0.21.1
						dataKey: ({ stats }) => {
							const used = stats && (stats.swap?.[1] ?? gbToBytes(stats.su ?? 0))
							return percent ? toPercent(used, swapTotal(stats)) : used
						},
						color: 2,
						opacity: 0.4,
					},
				]}
			></AreaChartDefault>
		</ChartCard>
	)
}
