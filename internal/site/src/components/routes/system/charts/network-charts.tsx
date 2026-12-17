import { useMemo } from "react"
import { t } from "@lingui/core/macro"
import AreaChartDefault from "@/components/charts/area-chart"
import { useContainerDataPoints } from "@/components/charts/hooks"
import { $containerFilter, $userSettings } from "@/lib/stores"
import { decimalString, formatBytes, toFixedFloat } from "@/lib/utils"
import type { ChartConfig } from "@/components/ui/chart"
import type { ChartData, SystemStatsRecord } from "@/types"
import { Separator } from "@/components/ui/separator"
import NetworkSheet, { ErrorsSheet, PacketsSheet, packetContentFormatter, packetTickFormatter } from "../network-sheet"
import { ChartCard, ContainerFilterBar, SelectAvgMax } from "../chart-card"
import { dockerOrPodman } from "../chart-data"

export function BandwidthChart({
	chartData,
	grid,
	dataEmpty,
	showMax,
	isLongerChart,
	maxValues,
	systemStats,
	fullWidth = false,
}: {
	chartData: ChartData
	grid: boolean
	dataEmpty: boolean
	showMax: boolean
	isLongerChart: boolean
	maxValues: boolean
	systemStats: SystemStatsRecord[]
	fullWidth?: boolean
}) {
	const maxValSelect = isLongerChart ? <SelectAvgMax max={maxValues} /> : null
	const userSettings = $userSettings.get()

	return (
		<ChartCard
			empty={dataEmpty}
			grid={grid}
			title={t`Bandwidth`}
			className={fullWidth ? "col-span-full" : undefined}
			cornerEl={
				<div className="flex gap-2">
					{maxValSelect}
					<NetworkSheet chartData={chartData} dataEmpty={dataEmpty} grid={grid} maxValues={maxValues} />
				</div>
			}
			description={t`Network traffic of public interfaces`}
			legend={true}
		>
			<AreaChartDefault
				chartData={chartData}
				legend={true}
				maxToggled={showMax}
				dataPoints={[
					{
						label: t`Sent`,
						dataKey(data: SystemStatsRecord) {
							if (showMax) {
								return data?.stats?.bm?.[0] ?? (data?.stats?.nsm ?? 0) * 1024 * 1024
							}
							return data?.stats?.b?.[0] ?? (data?.stats?.ns ?? 0) * 1024 * 1024
						},
						color: 5,
						opacity: 0.2,
					},
					{
						label: t`Received`,
						dataKey(data: SystemStatsRecord) {
							if (showMax) {
								return data?.stats?.bm?.[1] ?? (data?.stats?.nrm ?? 0) * 1024 * 1024
							}
							return data?.stats?.b?.[1] ?? (data?.stats?.nr ?? 0) * 1024 * 1024
						},
						color: 2,
						opacity: 0.2,
					},
				]
					// try to place the lesser number in front for better visibility
					.sort(() => (systemStats.at(-1)?.stats.b?.[1] ?? 0) - (systemStats.at(-1)?.stats.b?.[0] ?? 0))}
				tickFormatter={(val) => {
					const { value, unit } = formatBytes(val, true, userSettings.unitNet, false)
					return `${toFixedFloat(value, value >= 10 ? 0 : 1)} ${unit}`
				}}
				contentFormatter={(data) => {
					const { value, unit } = formatBytes(data.value, true, userSettings.unitNet, false)
					return `${decimalString(value, value >= 100 ? 1 : 2)} ${unit}`
				}}
				showTotal={true}
			/>
		</ChartCard>
	)
}

/** Sum a `nip` rate index across all interfaces */
function sumPacketRate(data: SystemStatsRecord, index: number) {
	const nip = data?.stats?.nip
	if (!nip) return undefined
	let total = 0
	for (const rates of Object.values(nip)) {
		total += rates[index] ?? 0
	}
	return total
}

interface PacketChartProps {
	chartData: ChartData
	grid: boolean
	dataEmpty: boolean
	maxValues: boolean
	systemStats: SystemStatsRecord[]
}

export function PacketsChart({ chartData, grid, dataEmpty, maxValues, systemStats }: PacketChartProps) {
	// agents before packet stats were added don't send `nip`
	if (!systemStats.at(-1)?.stats?.nip) {
		return null
	}

	return (
		<ChartCard
			empty={dataEmpty}
			grid={grid}
			title={t`Packets`}
			cornerEl={<PacketsSheet chartData={chartData} dataEmpty={dataEmpty} grid={grid} maxValues={maxValues} />}
			description={t`Packets per second on public interfaces`}
			legend={true}
		>
			<AreaChartDefault
				chartData={chartData}
				dataPoints={[
					{ label: t`Sent`, dataKey: (data) => sumPacketRate(data, 0), color: 5, opacity: 0.2 },
					{ label: t`Received`, dataKey: (data) => sumPacketRate(data, 1), color: 2, opacity: 0.2 },
				]}
				tickFormatter={packetTickFormatter}
				contentFormatter={packetContentFormatter}
				legend={true}
				showTotal={true}
			/>
		</ChartCard>
	)
}

export function NetworkErrorsChart({ chartData, grid, dataEmpty, maxValues, systemStats }: PacketChartProps) {
	if (!systemStats.at(-1)?.stats?.nip) {
		return null
	}

	return (
		<ChartCard
			empty={dataEmpty}
			grid={grid}
			title={t`Errors & Discards`}
			cornerEl={<ErrorsSheet chartData={chartData} dataEmpty={dataEmpty} grid={grid} maxValues={maxValues} />}
			description={t`Packet errors and discards per second on public interfaces`}
			legend={true}
		>
			<AreaChartDefault
				chartData={chartData}
				dataPoints={[
					{ label: t`Errors Sent`, dataKey: (data) => sumPacketRate(data, 2), color: 5, opacity: 0.2 },
					{ label: t`Errors Received`, dataKey: (data) => sumPacketRate(data, 3), color: 2, opacity: 0.2 },
					{ label: t`Discards Sent`, dataKey: (data) => sumPacketRate(data, 4), color: 3, opacity: 0.2 },
					{ label: t`Discards Received`, dataKey: (data) => sumPacketRate(data, 5), color: 1, opacity: 0.2 },
				]}
				tickFormatter={packetTickFormatter}
				contentFormatter={packetContentFormatter}
				legend={true}
				showTotal={true}
			/>
		</ChartCard>
	)
}

export function ContainerNetworkChart({
	chartData,
	grid,
	dataEmpty,
	isPodman,
	networkConfig,
	customData = chartData.containerData,
	filterStore = $containerFilter,
	title,
	description,
	io = "net",
}: {
	chartData: ChartData
	grid: boolean
	dataEmpty: boolean
	isPodman: boolean
	networkConfig: ChartConfig
	/** series data, defaults to container data */
	customData?: ChartData["containerData"]
	/** filter store, defaults to the container filter */
	filterStore?: typeof $containerFilter
	title?: string
	description?: string
	/** "net" charts bandwidth (b: [sent, recv]), "disk" charts disk I/O (d: [read, write]) */
	io?: "net" | "disk"
}) {
	const userSettings = $userSettings.get()
	const unit = io === "disk" ? userSettings.unitDisk : userSettings.unitNet

	const getIoBytes = useMemo(() => {
		if (io === "disk") {
			return (record?: { d?: [number, number] }): [number, number] => [
				Number(record?.d?.[0]) || 0,
				Number(record?.d?.[1]) || 0,
			]
		}
		// returns [sent, recv], falling back to deprecated MB fields
		return (record?: { b?: [number, number]; ns?: number; nr?: number }): [number, number] => {
			if (record?.b?.length && record.b.length >= 2) {
				return [Number(record.b[0]) || 0, Number(record.b[1]) || 0]
			}
			return [(record?.ns ?? 0) * 1024 * 1024, (record?.nr ?? 0) * 1024 * 1024]
		}
	}, [io])

	const { dataPoints, filteredKeys } = useContainerDataPoints(
		networkConfig,
		(key, data) => {
			const payload = data[key]
			if (!payload) return null
			const [a, b] = getIoBytes(payload)
			return a + b
		},
		filterStore
	)

	const contentFormatter = useMemo(() => {
		// net: first value is sent (tx), second is received (rx). disk: read, write.
		const formatIo = ([first, second]: [number, number]) => {
			const firstFmt = formatBytes(first, true, unit, false)
			const secondFmt = formatBytes(second, true, unit, false)
			if (io === "disk") {
				return (
					<span className="flex">
						{decimalString(firstFmt.value)} {firstFmt.unit}
						<span className="opacity-70 ms-0.5"> {t({ message: "read", comment: "Disk read" })} </span>
						<Separator orientation="vertical" className="h-3 mx-1.5 bg-primary/40" />
						{decimalString(secondFmt.value)} {secondFmt.unit}
						<span className="opacity-70 ms-0.5"> {t({ message: "write", comment: "Disk write" })}</span>
					</span>
				)
			}
			return (
				<span className="flex">
					{decimalString(secondFmt.value)} {secondFmt.unit}
					<span className="opacity-70 ms-0.5"> rx </span>
					<Separator orientation="vertical" className="h-3 mx-1.5 bg-primary/40" />
					{decimalString(firstFmt.value)} {firstFmt.unit}
					<span className="opacity-70 ms-0.5"> tx</span>
				</span>
			)
		}
		// biome-ignore lint/suspicious/noExplicitAny: recharts tooltip item
		return (item: any, key: string) => {
			try {
				if (key === "__total__") {
					const total: [number, number] = [0, 0]
					const payloadData = item?.payload && typeof item.payload === "object" ? item.payload : {}
					for (const [containerKey, value] of Object.entries(payloadData)) {
						if (!value || typeof value !== "object") continue
						if (filteredKeys.has(containerKey)) continue
						const [a, b] = getIoBytes(value as { b?: [number, number]; d?: [number, number] })
						total[0] += a
						total[1] += b
					}
					return formatIo(total)
				}
				return formatIo(getIoBytes(item?.payload?.[key]))
			} catch {
				return null
			}
		}
	}, [filteredKeys, unit, io, getIoBytes])

	return (
		<ChartCard
			empty={dataEmpty}
			grid={grid}
			title={title ?? dockerOrPodman(t`Docker Network I/O`, isPodman)}
			description={description ?? t`Network traffic of containers`}
			cornerEl={<ContainerFilterBar chartConfig={networkConfig} store={filterStore} />}
			legend={true}
		>
			<AreaChartDefault
				chartData={chartData}
				customData={customData}
				legend={true}
				dataPoints={dataPoints}
				tickFormatter={(val) => {
					const { value, unit: tickUnit } = formatBytes(val, true, unit, false)
					return `${toFixedFloat(value, value >= 10 ? 0 : 1)} ${tickUnit}`
				}}
				contentFormatter={contentFormatter}
				showTotal={true}
				reverseStackOrder={true}
				hiddenKeys={filteredKeys}
				truncate={true}
				itemSorter={(a, b) => b.value - a.value}
			/>
		</ChartCard>
	)
}
