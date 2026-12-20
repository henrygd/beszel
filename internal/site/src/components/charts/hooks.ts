import { useMemo, useState } from "react"
import { useStore } from "@nanostores/react"
import type { ChartConfig } from "@/components/ui/chart"
import type { ReadableAtom } from "nanostores"
import type { ChartData, SystemStats, SystemStatsRecord } from "@/types"
import type { DataPoint } from "./area-chart"
import { $containerFilter, $containerStackFilter, $containerStacks, $userSettings } from "@/lib/stores"
import { getContainerColors } from "@/lib/container-colors"
import { containerInStack } from "@/lib/container-stacks"

/** Chart configurations for CPU, memory, network, and disk I/O usage charts */
export interface ContainerChartConfigs {
	cpu: ChartConfig
	memory: ChartConfig
	network: ChartConfig
	/** only populated for data with disk I/O (proxmox guests) */
	diskio: ChartConfig
}

/**
 * Generates chart configurations for container metrics visualization.
 * Colors follow each chart's own usage ranking unless the user chose consistent container colors.
 * @param containerData - Array of container statistics data points
 * @returns Chart configurations for CPU, memory, and network metrics
 */
export function useContainerChartConfigs(containerData: ChartData["containerData"]): ContainerChartConfigs {
	const consistentColors = useStore($userSettings, { keys: ["containerColors"] }).containerColors === "consistent"
	return useMemo(() => {
		const configs = {
			cpu: {} as ChartConfig,
			memory: {} as ChartConfig,
			network: {} as ChartConfig,
			diskio: {} as ChartConfig,
		}

		// Aggregate usage metrics for each container
		const totalUsage = {
			cpu: new Map<string, number>(),
			memory: new Map<string, number>(),
			network: new Map<string, number>(),
			diskio: new Map<string, number>(),
		}

		// Number of records each container appears in
		const recordCounts = new Map<string, number>()

		// Process each data point to calculate totals
		for (let i = 0; i < containerData.length; i++) {
			const stats = containerData[i]
			const containerNames = Object.keys(stats)

			for (let j = 0; j < containerNames.length; j++) {
				const containerName = containerNames[j]
				// Skip metadata field
				if (containerName === "created") {
					continue
				}

				const containerStats = stats[containerName]
				if (!containerStats) {
					continue
				}

				recordCounts.set(containerName, (recordCounts.get(containerName) ?? 0) + 1)

				// Accumulate metrics for CPU, memory, and network
				const currentCpu = totalUsage.cpu.get(containerName) ?? 0
				const currentMemory = totalUsage.memory.get(containerName) ?? 0
				const currentNetwork = totalUsage.network.get(containerName) ?? 0
				const sentBytes = containerStats.b?.[0] ?? (containerStats.ns ?? 0) * 1024 * 1024
				const recvBytes = containerStats.b?.[1] ?? (containerStats.nr ?? 0) * 1024 * 1024

				totalUsage.cpu.set(containerName, currentCpu + (containerStats.c ?? 0))
				totalUsage.memory.set(containerName, currentMemory + (containerStats.m ?? 0))
				totalUsage.network.set(containerName, currentNetwork + sentBytes + recvBytes)
				if (containerStats.d) {
					const currentDiskIo = totalUsage.diskio.get(containerName) ?? 0
					totalUsage.diskio.set(containerName, currentDiskIo + containerStats.d[0] + containerStats.d[1])
				}
			}
		}

		// With consistent colors, assign them once so each container keeps the same color across charts
		const colors = consistentColors ? getContainerColors(recordCounts) : undefined

		// Generate chart configurations for each metric type, ordered by that metric's usage
		Object.entries(totalUsage).forEach(([chartType, usageMap]) => {
			const sortedContainers = Array.from(usageMap.entries()).sort(([, a], [, b]) => b - a)
			const chartConfig = {} as Record<string, { label: string; color: string }>

			const count = sortedContainers.length
			for (let i = 0; i < count; i++) {
				const [containerName] = sortedContainers[i]
				chartConfig[containerName] = {
					label: containerName,
					color:
						colors?.get(containerName) ?? `hsl(${(i * 360) / count}, var(--chart-saturation), var(--chart-lightness))`,
				}
			}

			configs[chartType as keyof typeof configs] = chartConfig
		})

		return configs
	}, [containerData, consistentColors])
}

/**
 * Whether any series has a numeric value in the data. Without one, recharts renders no y-axis
 * ticks, so the y-axis width is never measured and the chart would stay hidden.
 */
export function hasChartValues<T>(data: T[], dataPoints?: { dataKey: (data: T) => unknown }[]) {
	return !!dataPoints?.some(({ dataKey }) => data.some((record) => typeof dataKey(record) === "number"))
}

/** Sets the correct width of the y axis in recharts based on the longest label */
export function useYAxisWidth() {
	const [yAxisWidth, setYAxisWidth] = useState(0)
	let maxChars = 0
	let timeout: ReturnType<typeof setTimeout>
	function updateYAxisWidth(str: string) {
		if (str.length > maxChars) {
			maxChars = str.length
			const div = document.createElement("div")
			div.className = "text-xs tabular-nums tracking-tighter table sr-only"
			div.textContent = str
			clearTimeout(timeout)
			timeout = setTimeout(() => {
				document.body.appendChild(div)
				const width = div.offsetWidth + 20 
				if (width > yAxisWidth) {
					setYAxisWidth(width)
				}
				document.body.removeChild(div)
			})
		}
		return str
	}
	return { yAxisWidth, updateYAxisWidth }
}

const emptyStackFilter: ReadonlySet<string> = new Set()

/**
 * Subscribes to a filter store (container filter by default) and returns filtered DataPoints for stacked container charts.
 * The container stack filter only applies when filtering by the container filter store.
 */
export function useContainerDataPoints(
	chartConfig: ChartConfig,
	// biome-ignore lint/suspicious/noExplicitAny: container data records have dynamic keys
	dataFn: (key: string, data: Record<string, any>) => number | null,
	filterStore: ReadableAtom<string> = $containerFilter
) {
	const filter = useStore(filterStore)
	const containerStackFilter = useStore($containerStackFilter)
	const stacks = useStore($containerStacks)
	const stackFilter = filterStore === $containerFilter ? containerStackFilter : emptyStackFilter
	const { dataPoints, filteredKeys } = useMemo(() => {
		const filterTerms = filter
			? filter
					.toLowerCase()
					.split(" ")
					.filter((term) => term.length > 0)
			: []
		const keys = Object.keys(chartConfig)
		const filtered = new Set(
			keys.filter(
				(key) =>
					(filterTerms.length > 0 && !filterTerms.some((term) => key.toLowerCase().includes(term))) ||
					(stackFilter.size > 0 && ![...stackFilter].some((stack) => containerInStack(key, stack, stacks)))
			)
		)
		// Leave out filtered series so the y axis rescales to the rest. If nothing matches,
		// dim them all instead, because a chart without series looks like it has no data.
		const dimmed = filtered.size === keys.length
		const points = keys
			.filter((key) => dimmed || !filtered.has(key))
			.map((key) => ({
				label: key,
				// biome-ignore lint/suspicious/noExplicitAny: container data records have dynamic keys
				dataKey: (data: Record<string, any>) => dataFn(key, data),
				color: chartConfig[key].color ?? "",
				opacity: dimmed ? 0.05 : 0.4,
				strokeOpacity: dimmed ? 0.1 : 1,
				activeDot: !dimmed,
				stackId: "a",
			}))
		return {
			// biome-ignore lint/suspicious/noExplicitAny: container data records have dynamic keys
			dataPoints: points as DataPoint<Record<string, any>>[],
			filteredKeys: filtered,
		}
	}, [chartConfig, filter, stackFilter, stacks])
	return { filter, dataPoints, filteredKeys }
}

// Assures consistent colors for network interfaces
export function useNetworkInterfaces(interfaces: SystemStats["ni"]) {
	const keys = Object.keys(interfaces ?? {})
	const sortedKeys = keys.sort((a, b) => (interfaces?.[b]?.[3] ?? 0) - (interfaces?.[a]?.[3] ?? 0))
	return {
		length: sortedKeys.length,
		data: (index = 3) => {
			return sortedKeys.map((key) => ({
				label: key,
				dataKey: ({ stats }: SystemStatsRecord) => stats?.ni?.[key]?.[index],
				color: `hsl(${220 + (((sortedKeys.indexOf(key) * 360) / sortedKeys.length) % 360)}, 70%, 50%)`,

				opacity: 0.3,
			}))
		},
		/** Error and discard counts from `nie` at the given index */
		errors: (index: number) => {
			return sortedKeys.map((key, i) => ({
				label: key,
				dataKey: ({ stats }: SystemStatsRecord) => stats?.nie?.[key]?.[index],
				color: `hsl(${220 + (((i * 360) / sortedKeys.length) % 360)}, 70%, 50%)`,
				opacity: 0.3,
			}))
		},
	}
}
