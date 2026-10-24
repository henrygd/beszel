import { t } from "@lingui/core/macro"
import AreaChartDefault from "@/components/charts/area-chart"
import { decimalString, formatBytes, formatCompactCount, toFixedFloat } from "@/lib/utils"
import type { DiskCapacity, SystemStatsRecord } from "@/types"
import { ChartCard, SelectAvgMax } from "../chart-card"
import { Unit } from "@/lib/enums"
import DiskIoSheet from "../disk-io-sheet"
import type { SystemData } from "../use-system-data"
import { useStore } from "@nanostores/react"
import { $userSettings } from "@/lib/stores"
import { percentContentFormatter, percentTickFormatter, toPercent, usePercentUsage } from "./usage-percent"

/** Legacy records and realtime data from older agents still use GB capacity fields. */
const gbToBytes = (gb?: number) => (gb === undefined ? undefined : gb * 1024 ** 3)

const diskTotal = (stats?: DiskCapacity) => stats?.disk?.[0] ?? gbToBytes(stats?.d)
const diskUsed = (stats?: DiskCapacity) => stats?.disk?.[1] ?? gbToBytes(stats?.du)

// Helpers for indexed dios/diosm access
const dios =
	(i: number) =>
	({ stats }: SystemStatsRecord) =>
		stats?.dios?.[i] ?? 0
const diosMax =
	(i: number) =>
	({ stats }: SystemStatsRecord) =>
		stats?.diosm?.[i] ?? 0
const extraDios =
	(name: string, i: number) =>
	({ stats }: SystemStatsRecord) =>
		stats?.efs?.[name]?.dios?.[i] ?? 0
const extraDiosMax =
	(name: string, i: number) =>
	({ stats }: SystemStatsRecord) =>
		stats?.efs?.[name]?.diosm?.[i] ?? 0

export const diskDataFns = {
	// usage
	usage: ({ stats }: SystemStatsRecord) => diskUsed(stats) ?? 0,
	extraUsage:
		(name: string) =>
		({ stats }: SystemStatsRecord) =>
			diskUsed(stats?.efs?.[name]) ?? 0,
	// usage as a percent of each record's disk size
	usagePercent: ({ stats }: SystemStatsRecord) => toPercent(diskUsed(stats), diskTotal(stats)),
	extraUsagePercent:
		(name: string) =>
		({ stats }: SystemStatsRecord) =>
			toPercent(diskUsed(stats?.efs?.[name]), diskTotal(stats?.efs?.[name])),
	// inodes
	inodesUsed: ({ stats }: SystemStatsRecord) => stats?.iu ?? 0,
	extraInodesUsed:
		(name: string) =>
		({ stats }: SystemStatsRecord) =>
			stats?.efs?.[name]?.iu ?? 0,
	inodesPercent: ({ stats }: SystemStatsRecord) => toPercent(stats?.iu ?? 0, stats?.it),
	extraInodesPercent:
		(name: string) =>
		({ stats }: SystemStatsRecord) =>
			toPercent(stats?.efs?.[name]?.iu ?? 0, stats?.efs?.[name]?.it),
	// throughput
	read: ({ stats }: SystemStatsRecord) => stats?.dio?.[0] ?? 0,
	readMax: ({ stats }: SystemStatsRecord) => stats?.diom?.[0] ?? 0,
	write: ({ stats }: SystemStatsRecord) => stats?.dio?.[1] ?? 0,
	writeMax: ({ stats }: SystemStatsRecord) => stats?.diom?.[1] ?? 0,
	// extra fs throughput
	extraRead:
		(name: string) =>
		({ stats }: SystemStatsRecord) =>
			stats?.efs?.[name]?.rb ?? 0,
	extraReadMax:
		(name: string) =>
		({ stats }: SystemStatsRecord) =>
			stats?.efs?.[name]?.rbm ?? 0,
	extraWrite:
		(name: string) =>
		({ stats }: SystemStatsRecord) =>
			stats?.efs?.[name]?.wb ?? 0,
	extraWriteMax:
		(name: string) =>
		({ stats }: SystemStatsRecord) =>
			stats?.efs?.[name]?.wbm ?? 0,
	// cumulative totals
	totalRead: ({ stats }: SystemStatsRecord) => stats?.diot?.[0] ?? 0,
	totalWrite: ({ stats }: SystemStatsRecord) => stats?.diot?.[1] ?? 0,
	extraTotalRead:
		(name: string) =>
		({ stats }: SystemStatsRecord) =>
			stats?.efs?.[name]?.tr ?? 0,
	extraTotalWrite:
		(name: string) =>
		({ stats }: SystemStatsRecord) =>
			stats?.efs?.[name]?.tw ?? 0,
	// read/write time
	readTime: dios(0),
	readTimeMax: diosMax(0),
	extraReadTime: (name: string) => extraDios(name, 0),
	extraReadTimeMax: (name: string) => extraDiosMax(name, 0),
	writeTime: dios(1),
	writeTimeMax: diosMax(1),
	extraWriteTime: (name: string) => extraDios(name, 1),
	extraWriteTimeMax: (name: string) => extraDiosMax(name, 1),
	// utilization (IoTime-based, 0-100%)
	util: dios(2),
	utilMax: diosMax(2),
	extraUtil: (name: string) => extraDios(name, 2),
	extraUtilMax: (name: string) => extraDiosMax(name, 2),
	// r_await / w_await: average service time per read/write operation (ms)
	rAwait: dios(3),
	rAwaitMax: diosMax(3),
	extraRAwait: (name: string) => extraDios(name, 3),
	extraRAwaitMax: (name: string) => extraDiosMax(name, 3),
	wAwait: dios(4),
	wAwaitMax: diosMax(4),
	extraWAwait: (name: string) => extraDios(name, 4),
	extraWAwaitMax: (name: string) => extraDiosMax(name, 4),
	// average queue depth: stored as queue_depth * 100 in Go, divided here
	weightedIO: ({ stats }: SystemStatsRecord) => (stats?.dios?.[5] ?? 0) / 100,
	weightedIOMax: ({ stats }: SystemStatsRecord) => (stats?.diosm?.[5] ?? 0) / 100,
	extraWeightedIO:
		(name: string) =>
		({ stats }: SystemStatsRecord) =>
			(stats?.efs?.[name]?.dios?.[5] ?? 0) / 100,
	extraWeightedIOMax:
		(name: string) =>
		({ stats }: SystemStatsRecord) =>
			(stats?.efs?.[name]?.diosm?.[5] ?? 0) / 100,
}

export function RootDiskCharts({ systemData }: { systemData: SystemData }) {
	return (
		<>
			<DiskUsageChart systemData={systemData} />
			<InodeUsageChart systemData={systemData} />
			<DiskIOChart systemData={systemData} />
		</>
	)
}

export function DiskUsageChart({ systemData, extraFsName }: { systemData: SystemData; extraFsName?: string }) {
	const { chartData, grid, dataEmpty } = systemData
	const percent = usePercentUsage()

	const lastStats = chartData.systemStats.at(-1)?.stats
	const capacity = extraFsName ? lastStats?.efs?.[extraFsName] : lastStats
	const diskSize = diskTotal(capacity) ?? NaN

	const rootName = systemData.system?.info?.rdn
	const rootLabel = rootName ?? t({ message: `Root`, context: "Root disk label" })
	const title = extraFsName ? `${extraFsName} ${t`Usage`}` : `${rootLabel} ${t`Usage`}`
	const description = t`Disk usage of ${{ extraFsName: extraFsName ?? rootLabel.toLowerCase() }}`

	return (
		<ChartCard empty={dataEmpty} grid={grid} title={title} description={description}>
			<AreaChartDefault
				// remount when the unit changes, as the chart memoizes its series without their dataKey
				key={percent ? "percent" : "bytes"}
				chartData={chartData}
				domain={[0, percent ? 100 : diskSize]}
				tickFormatter={
					percent
						? percentTickFormatter
						: (val) => {
								const { value, unit } = formatBytes(val, false, Unit.Bytes)
								return `${toFixedFloat(value, value >= 10 ? 0 : 1)} ${unit}`
							}
				}
				contentFormatter={
					percent
						? percentContentFormatter
						: ({ value }) => {
								const { value: convertedValue, unit } = formatBytes(value, false, Unit.Bytes)
								return `${decimalString(convertedValue)} ${unit}`
							}
				}
				dataPoints={[
					{
						label: t`Disk Usage`,
						color: 4,
						opacity: 0.4,
						dataKey: percent
							? extraFsName
								? diskDataFns.extraUsagePercent(extraFsName)
								: diskDataFns.usagePercent
							: extraFsName
								? diskDataFns.extraUsage(extraFsName)
								: diskDataFns.usage,
					},
				]}
			></AreaChartDefault>
		</ChartCard>
	)
}

export function InodeUsageChart({ systemData, extraFsName }: { systemData: SystemData; extraFsName?: string }) {
	const { chartData, grid, dataEmpty } = systemData
	const percent = usePercentUsage()

	const hasInodes = chartData.systemStats?.some((record) => {
		if (extraFsName) {
			return (record.stats?.efs?.[extraFsName]?.it ?? 0) > 0
		}
		return (record.stats?.it ?? 0) > 0
	})
	if (!hasInodes) {
		return null
	}

	let inodesTotal = chartData.systemStats?.at(-1)?.stats.it ?? NaN
	if (extraFsName) {
		inodesTotal = chartData.systemStats?.at(-1)?.stats.efs?.[extraFsName]?.it ?? NaN
	}

	const rootName = systemData.system?.info?.rdn
	const rootLabel = rootName ?? t({ message: `Root`, context: "Root disk label" })
	const title = extraFsName ? `${extraFsName} ${t`Inodes`}` : `${rootLabel} ${t`Inodes`}`
	const description = t`Inode usage of ${{extraFsName: extraFsName ?? rootLabel.toLowerCase()}}`

	return (
		<ChartCard empty={dataEmpty} grid={grid} title={title} description={description}>
			<AreaChartDefault
				// remount when the unit changes, as the chart memoizes its series without their dataKey
				key={percent ? "percent" : "count"}
				chartData={chartData}
				domain={[0, percent ? 100 : inodesTotal]}
				tickFormatter={percent ? percentTickFormatter : (val) => formatCompactCount(val)}
				contentFormatter={percent ? percentContentFormatter : ({ value }) => formatCompactCount(value)}
				dataPoints={[
					{
						label: t`Inode Usage`,
						color: 5,
						opacity: 0.4,
						dataKey: percent
							? extraFsName
								? diskDataFns.extraInodesPercent(extraFsName)
								: diskDataFns.inodesPercent
							: extraFsName
								? diskDataFns.extraInodesUsed(extraFsName)
								: diskDataFns.inodesUsed,
					},
				]}
			></AreaChartDefault>
		</ChartCard>
	)
}

export function DiskIOChart({ systemData, extraFsName }: { systemData: SystemData; extraFsName?: string }) {
	const { chartData, grid, dataEmpty, showMax, isLongerChart, maxValues } = systemData
	const maxValSelect = isLongerChart ? <SelectAvgMax max={maxValues} /> : null
	const userSettings = useStore($userSettings)

	if (!chartData.systemStats?.length) {
		return null
	}

	const rootName = systemData.system?.info?.rdn
	const rootLabel = rootName ?? t({ message: `Root`, context: "Root disk label" })
	const title = t`${{ diskName: extraFsName ?? rootLabel }} I/O`
	const description = t`Throughput of ${{ extraFsName: extraFsName ?? rootLabel.toLowerCase() }}`

	const hasMoreIOMetrics = chartData.systemStats?.some((record) => record.stats?.dios?.at(0))

	let CornerEl = maxValSelect
	if (hasMoreIOMetrics) {
		CornerEl = (
			<div className="flex gap-2">
				{maxValSelect}
				<DiskIoSheet systemData={systemData} extraFsName={extraFsName} title={title} description={description} />
			</div>
		)
	}

	let readFn = showMax ? diskDataFns.readMax : diskDataFns.read
	let writeFn = showMax ? diskDataFns.writeMax : diskDataFns.write
	if (extraFsName) {
		readFn = showMax ? diskDataFns.extraReadMax(extraFsName) : diskDataFns.extraRead(extraFsName)
		writeFn = showMax ? diskDataFns.extraWriteMax(extraFsName) : diskDataFns.extraWrite(extraFsName)
	}

	return (
		<ChartCard
			empty={dataEmpty}
			grid={grid}
			title={title}
			description={description}
			cornerEl={CornerEl}
		>
			<AreaChartDefault
				chartData={chartData}
				maxToggled={showMax}
				showTotal={true}
				dataPoints={[
					{
						label: t({ message: "Write", comment: "Disk write" }),
						dataKey: writeFn,
						color: 3,
						opacity: 0.3,
					},
					{
						label: t({ message: "Read", comment: "Disk read" }),
						dataKey: readFn,
						color: 1,
						opacity: 0.3,
					},
				]}
				tickFormatter={(val) => {
					const { value, unit } = formatBytes(val, true, userSettings.unitDisk, false)
					return `${toFixedFloat(value, value >= 10 ? 0 : 1)} ${unit}`
				}}
				contentFormatter={({ value }) => {
					const { value: convertedValue, unit } = formatBytes(value, true, userSettings.unitDisk, false)
					return `${decimalString(convertedValue, convertedValue >= 100 ? 1 : 2)} ${unit}`
				}}
			/>
		</ChartCard>
	)
}

export function DiskUtilizationChart({ systemData, extraFsName }: { systemData: SystemData; extraFsName?: string }) {
	const { chartData, grid, dataEmpty, showMax, isLongerChart, maxValues } = systemData
	const maxValSelect = isLongerChart ? <SelectAvgMax max={maxValues} /> : null

	if (!chartData.systemStats?.length) {
		return null
	}

	let utilFn = showMax ? diskDataFns.utilMax : diskDataFns.util
	if (extraFsName) {
		utilFn = showMax ? diskDataFns.extraUtilMax(extraFsName) : diskDataFns.extraUtil(extraFsName)
	}
	return (
		<ChartCard
			cornerEl={maxValSelect}
			empty={dataEmpty}
			grid={grid}
			title={t({
				message: `I/O Utilization`,
				context: "Percent of time the disk is busy with I/O",
			})}
			description={t`Percent of time the disk is busy with I/O`}
			className="min-h-auto"
		>
			<AreaChartDefault
				chartData={chartData}
				tickFormatter={(val) => `${toFixedFloat(val, 2)}%`}
				contentFormatter={({ value }) => `${decimalString(value)}%`}
				maxToggled={showMax}
				chartProps={{ syncId: "io" }}
				dataPoints={[
					{
						label: t({ message: "Utilization", context: "Disk I/O utilization" }),
						dataKey: utilFn,
						color: 1,
						opacity: 0.4,
					},
				]}
			/>
		</ChartCard>
	)
}

export function ExtraFsCharts({ systemData }: { systemData: SystemData }) {
	const { systemStats } = systemData.chartData

	const extraFs = systemStats?.at(-1)?.stats.efs

	if (!extraFs || Object.keys(extraFs).length === 0) {
		return null
	}

	return (
		<div className="grid xl:grid-cols-2 gap-4">
			{Object.keys(extraFs)
				.sort((a, b) => a.localeCompare(b))
				.map((extraFsName) => {
					return (
						<div key={extraFsName} className="contents">
							<DiskUsageChart systemData={systemData} extraFsName={extraFsName} />
							<InodeUsageChart systemData={systemData} extraFsName={extraFsName} />
							<DiskIOChart systemData={systemData} extraFsName={extraFsName} />
						</div>
					)
				})}
		</div>
	)
}
