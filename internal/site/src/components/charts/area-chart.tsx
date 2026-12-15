import { type ReactNode, useMemo } from "react"
import { Area, AreaChart, CartesianGrid, YAxis } from "recharts"
import {
	ChartContainer,
	ChartLegend,
	ChartLegendContent,
	ChartTooltip,
	ChartTooltipContent,
	fixedDomainTicks,
} from "@/components/ui/chart"
import { chartMargin, cn, formatShortDate } from "@/lib/utils"
import type { ChartData, SystemStatsRecord } from "@/types"
import { hasChartValues, useYAxisWidth } from "./hooks"
import { ChartNoValues } from "./chart-no-values"
import { useChartSnapshot } from "./chart-snapshot"
import { isolatedDot } from "./isolated-dot"
import { useChartSync } from "./sync"
import type { AxisDomain } from "recharts/types/util/types"
import { useIntersectionObserver } from "@/lib/use-intersection-observer"

export type DataPoint<T = SystemStatsRecord> = {
	label: string
	dataKey: (data: T) => number | null | undefined
	color: number | string
	opacity: number
	stackId?: string | number
	order?: number
	strokeOpacity?: number
	strokeDasharray?: string
	/** Leave this series out of the stacked tooltip sum. */
	excludeFromTotal?: boolean
	activeDot?: boolean
}

export default function AreaChartDefault({
	chartData,
	customData,
	max,
	maxToggled,
	tickFormatter,
	contentFormatter,
	dataPoints,
	domain,
	/** Leave the Y scale to Recharts. Does not apply the [0, "auto"] fallback. */
	autoYDomain = false,
	legend,
	itemSorter,
	showTotal = false,
	reverseStackOrder = false,
	hideYAxis = false,
	filter,
	hiddenKeys,
	truncate = false,
	chartProps,
}: {
	chartData: ChartData
	// biome-ignore lint/suspicious/noExplicitAny: accepts different data source types (systemStats or containerData)
	customData?: any[]
	max?: number
	maxToggled?: boolean
	tickFormatter: (value: number, index: number) => string
	// biome-ignore lint/suspicious/noExplicitAny: recharts tooltip item interop
	contentFormatter: (item: any, key: string) => ReactNode
	// biome-ignore lint/suspicious/noExplicitAny: accepts DataPoint with different generic types
	dataPoints?: DataPoint<any>[]
	domain?: AxisDomain
	autoYDomain?: boolean
	legend?: boolean
	showTotal?: boolean
	// biome-ignore lint/suspicious/noExplicitAny: recharts tooltip item interop
	itemSorter?: (a: any, b: any) => number
	reverseStackOrder?: boolean
	hideYAxis?: boolean
	filter?: string
	/** Series names to leave out of the tooltip, used instead of `filter` when given */
	hiddenKeys?: Set<string>
	truncate?: boolean
	chartProps?: Omit<React.ComponentProps<typeof AreaChart>, "data" | "margin">
}) {
	const { yAxisWidth, updateYAxisWidth } = useYAxisWidth()
	const { isIntersecting, ref } = useIntersectionObserver({ freeze: false })
	const chartSync = useChartSync(isIntersecting)
	const {
		data: displayData,
		points: displayPoints,
		maxToggled: displayMaxToggled,
		axis: XAxis,
	} = useChartSnapshot(
		{ data: customData ?? chartData.systemStats ?? [], points: dataPoints, maxToggled, chartTime: chartData.chartTime },
		isIntersecting
	)

	// Use a stable key derived from data point identities and visual properties.
	const areasKey = useMemo(
		() =>
			displayPoints
				?.map(
					(d) =>
						`${d.label}:${d.color}:${d.opacity}:${d.strokeOpacity}:${d.strokeDasharray}:${d.excludeFromTotal}:${d.stackId}:${d.order}:${d.activeDot}`
				)
				.join("\0"),
		[displayPoints]
	)

	const Areas = useMemo(() => {
		return displayPoints?.map((dataPoint, i) => {
			let { color } = dataPoint
			if (typeof color === "number") {
				color = `var(--chart-${color})`
			}
			return (
				<Area
					key={dataPoint.label}
					dataKey={dataPoint.dataKey}
					name={dataPoint.label}
					type="monotoneX"
					fill={color}
					fillOpacity={dataPoint.opacity}
					stroke={color}
					strokeOpacity={dataPoint.strokeOpacity}
					strokeDasharray={dataPoint.strokeDasharray}
					isAnimationActive={false}
					stackId={dataPoint.stackId}
					order={dataPoint.order || i}
					activeDot={dataPoint.activeDot ?? true}
					dot={isolatedDot}
				/>
			)
		})
	}, [areasKey, displayMaxToggled])

	return useMemo(() => {
		if (displayData.length === 0) {
			return null
		}
		if (!hasChartValues(displayData, displayPoints)) {
			return <ChartNoValues ref={ref} />
		}
		// if (logRender) {
		// console.log("Rendered", dataPoints?.map((d) => d.label).join(", "), new Date())
		// }
		const yDomain = autoYDomain ? undefined : (domain ?? [0, max ?? "auto"])
		const yScale = autoYDomain ? {} : { domain: yDomain, ticks: fixedDomainTicks(yDomain) }
		const excludeFromTotal = new Set(
			displayPoints?.filter((point) => point.excludeFromTotal).map((point) => point.label)
		)
		return (
			<ChartContainer
				ref={ref}
				className={cn("h-full w-full absolute aspect-auto bg-card opacity-0 transition-opacity", chartSync.className, {
					"opacity-100": yAxisWidth || hideYAxis,
					"ps-4": hideYAxis,
				})}
			>
				<AreaChart
					reverseStackOrder={reverseStackOrder}
					accessibilityLayer
					data={displayData}
					margin={hideYAxis ? { ...chartMargin, left: 5 } : chartMargin}
					{...chartProps}
					{...chartSync.syncProps}
				>
					<CartesianGrid vertical={false} />
					{!hideYAxis && (
						<YAxis
							direction="ltr"
							orientation={chartData.orientation}
							className="tracking-tighter"
							width={yAxisWidth}
							{...yScale}
							tickFormatter={(value, index) => updateYAxisWidth(tickFormatter(value, index))}
							tickLine={false}
							axisLine={false}
						/>
					)}
					{XAxis}
					<ChartTooltip
						animationEasing="ease-out"
						animationDuration={150}
						// @ts-expect-error
						itemSorter={itemSorter}
						content={
							<ChartTooltipContent
								labelFormatter={(_, data) => formatShortDate(data[0].payload.created)}
								contentFormatter={contentFormatter}
								showTotal={showTotal}
								excludeFromTotal={excludeFromTotal}
								filter={filter}
								hiddenKeys={hiddenKeys}
								truncate={truncate}
							/>
						}
					/>
					{Areas}
					{legend && <ChartLegend content={<ChartLegendContent exclude={hiddenKeys} />} />}
				</AreaChart>
			</ChartContainer>
		)
	}, [displayData, displayPoints, yAxisWidth, filter, hiddenKeys, Areas, XAxis, chartSync, domain, autoYDomain, max])
}
