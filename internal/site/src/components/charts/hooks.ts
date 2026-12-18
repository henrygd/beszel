import { useMemo, useState } from "react"
import { useStore } from "@nanostores/react"
import type { ChartConfig } from "@/components/ui/chart"
import { atom, type ReadableAtom } from "nanostores"
import type { ChartData, SystemStats, SystemStatsRecord } from "@/types"
import type { DataPoint } from "./area-chart"
import { $containerSelection, $containerStackFilter, $containerStacks } from "@/lib/stores"
import { filterByStacks } from "@/lib/container-stacks"

/** Chart configurations for CPU, memory, network, and disk I/O usage charts */
export interface ContainerChartConfigs {
	cpu: ChartConfig
	memory: ChartConfig
	network: ChartConfig
	/** only populated for data with disk I/O (proxmox guests) */
	diskio: ChartConfig
}

/**
 * Generates chart configurations for container metrics visualization
 * @param containerData - Array of container statistics data points
 * @returns Chart configurations for CPU, memory, and network metrics
 */
export function useContainerChartConfigs(containerData: ChartData["containerData"]): ContainerChartConfigs {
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

		// Assign colors once, ordered by name, so each container keeps the same color across charts
		const sortedByName = Array.from(totalUsage.cpu.keys()).sort((a, b) => a.localeCompare(b))
		const colors = new Map<string, string>()
		for (let i = 0; i < sortedByName.length; i++) {
			const hue = ((i * 360) / sortedByName.length) % 360
			colors.set(sortedByName[i], `hsl(${hue}, var(--chart-saturation), var(--chart-lightness))`)
		}

		// Generate chart configurations for each metric type, ordered by that metric's usage
		Object.entries(totalUsage).forEach(([chartType, usageMap]) => {
			const sortedContainers = Array.from(usageMap.entries()).sort(([, a], [, b]) => b - a)
			const chartConfig = {} as Record<string, { label: string; color: string }>

			for (const [containerName] of sortedContainers) {
				chartConfig[containerName] = {
					label: containerName,
					color: colors.get(containerName) ?? "",
				}
			}

			configs[chartType as keyof typeof configs] = chartConfig
		})

		return configs
	}, [containerData])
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
const emptySelection: readonly string[] = []
const noTextFilter = atom("")

/**
 * Returns filtered DataPoints for stacked container charts.
 * Without a filter store, the chart follows the container selection and stack filter.
 * With one (e.g. Proxmox guests), it follows that store's text filter instead.
 */
export function useContainerDataPoints(
	chartConfig: ChartConfig,
	// biome-ignore lint/suspicious/noExplicitAny: container data records have dynamic keys
	dataFn: (key: string, data: Record<string, any>) => number | null,
	filterStore?: ReadableAtom<string>
) {
	const isContainerChart = !filterStore
	const filter = useStore(filterStore ?? noTextFilter)
	const containerSelection = useStore($containerSelection)
	const containerStackFilter = useStore($containerStackFilter)
	const stacks = useStore($containerStacks)
	const selection = isContainerChart ? containerSelection : emptySelection
	const stackFilter = isContainerChart ? containerStackFilter : emptyStackFilter
	const { dataPoints, filteredKeys } = useMemo(() => {
		const filterTerms = filter
			? filter
					.toLowerCase()
					.split(" ")
					.filter((term) => term.length > 0)
			: []
		const inStacks = new Set(filterByStacks(Object.keys(chartConfig), stackFilter, stacks))
		// selected containers outside the selected stacks are ignored, so the two filters can't exclude everything
		const selected = new Set(filterByStacks(selection, stackFilter, stacks))
		const filtered = new Set<string>()
		// biome-ignore lint/suspicious/noExplicitAny: container data records have dynamic keys
		const points: DataPoint<Record<string, any>>[] = []
		for (const key of Object.keys(chartConfig)) {
			// containers outside the selection or selected stacks are removed entirely so the y axis rescales
			if (!inStacks.has(key) || (selected.size > 0 && !selected.has(key))) {
				filtered.add(key)
				continue
			}
			const isFiltered = filterTerms.length > 0 && !filterTerms.some((term) => key.toLowerCase().includes(term))
			if (isFiltered) filtered.add(key)
			points.push({
				label: key,
				// biome-ignore lint/suspicious/noExplicitAny: container data records have dynamic keys
				dataKey: (data: Record<string, any>) => dataFn(key, data),
				color: chartConfig[key].color ?? "",
				opacity: isFiltered ? 0.05 : 0.4,
				strokeOpacity: isFiltered ? 0.1 : 1,
				activeDot: !isFiltered,
				stackId: "a",
			})
		}
		return {
			// biome-ignore lint/suspicious/noExplicitAny: container data records have dynamic keys
			dataPoints: points as DataPoint<Record<string, any>>[],
			filteredKeys: filtered,
		}
	}, [chartConfig, filter, selection, stackFilter, stacks])
	return { dataPoints, filteredKeys }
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
