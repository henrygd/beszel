import { type ReactNode, useCallback, useMemo, useState } from "react"
import { CartesianGrid, Line, LineChart, YAxis } from "recharts"
import {
	ChartContainer,
	ChartLegend,
	ChartLegendContent,
	ChartTooltip,
	ChartTooltipContent,
	fixedDomainTicks,
} from "@/components/ui/chart"
import { chartMargin, cn, formatShortDate } from "@/lib/utils"
import type { ChartOptions, SystemStatsRecord } from "@/types"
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
	stackId?: string | number
	order?: number
	strokeOpacity?: number
	activeDot?: boolean
	dot?: boolean | typeof isolatedDot
	/** Which Y axis this series plots against. Defaults to "left". */
	yAxisId?: "left" | "right"
	strokeDasharray?: string
}

export default function LineChartDefault({
	chartData,
	customData,
	max,
	maxToggled,
	tickFormatter,
	tickFormatter2,
	contentFormatter,
	dataPoints,
	domain,
	domain2,
	max2,
	legend,
	interactiveLegend,
	itemSorter,
	showTotal = false,
	reverseStackOrder = false,
	hideYAxis = false,
	filter,
	hiddenKeys,
	truncate = false,
	chartProps,
	connectNulls,
}: {
	chartData: ChartOptions & { systemStats?: SystemStatsRecord[] }
	// biome-ignore lint/suspicious/noExplicitAny: accepts different data source types (systemStats or containerData)
	customData?: any[]
	max?: number
	max2?: number
	maxToggled?: boolean
	tickFormatter: (value: number, index: number) => string
	/** Tick formatter for the right ("right"-yAxisId) axis, when any dataPoint uses it. */
	tickFormatter2?: (value: number, index: number) => string
	// biome-ignore lint/suspicious/noExplicitAny: recharts tooltip item interop
	contentFormatter: (item: any, key: string) => ReactNode
	// biome-ignore lint/suspicious/noExplicitAny: accepts DataPoint with different generic types
	dataPoints?: DataPoint<any>[]
	domain?: AxisDomain
	/** Domain for the right axis, when any dataPoint uses it. */
	domain2?: AxisDomain
	legend?: boolean
	interactiveLegend?: boolean
	showTotal?: boolean
	// biome-ignore lint/suspicious/noExplicitAny: recharts tooltip item interop
	itemSorter?: (a: any, b: any) => number
	reverseStackOrder?: boolean
	hideYAxis?: boolean
	filter?: string
	/** Series names to leave out of the tooltip and legend, used instead of `filter` when given */
	hiddenKeys?: Set<string>
	truncate?: boolean
	chartProps?: Omit<React.ComponentProps<typeof LineChart>, "data" | "margin">
	connectNulls?: boolean
}) {
	const { yAxisWidth, updateYAxisWidth } = useYAxisWidth()
	const [hiddenSeries, setHiddenSeries] = useState<Set<string>>()
	const toggleSeries = useCallback((label: string) => {
		setHiddenSeries((current) => {
			const next = new Set(current)
			if (!next.delete(label)) next.add(label)
			return next
		})
	}, [])
	// fixed width for the secondary axis rather than measured, since its labels (e.g. loss %) are short
	// and predictable, and this avoids depending on a second async width-measurement pass to settle
	const rightAxisWidth = 38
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
	const hasRightAxis = !!displayPoints?.some((dp) => dp.yAxisId === "right")

	// Use a stable key derived from data point identities and visual properties.
	const linesKey = useMemo(
		() =>
			displayPoints
				?.map((d) => {
					const dot = typeof d.dot === "function" ? "isolated" : d.dot
					return `${d.label}:${d.color}:${d.strokeOpacity}:${d.order}:${d.activeDot}:${dot}:${d.yAxisId}:${d.strokeDasharray}`
				})
				.join("\0"),
		[displayPoints]
	)

	const Lines = useMemo(() => {
		return displayPoints?.map((dataPoint, i) => {
			let { color } = dataPoint
			if (typeof color === "number") {
				color = `var(--chart-${color})`
			}
			return (
				<Line
					key={dataPoint.label}
					yAxisId={dataPoint.yAxisId ?? "left"}
					dataKey={dataPoint.dataKey}
					name={dataPoint.label}
					hide={hiddenSeries?.has(dataPoint.label)}
					type="monotoneX"
					dot={dataPoint.dot ?? (connectNulls ? false : isolatedDot)}
					strokeWidth={1.5}
					stroke={color}
					strokeOpacity={dataPoint.strokeOpacity}
					strokeDasharray={dataPoint.strokeDasharray}
					isAnimationActive={false}
					// stackId={dataPoint.stackId}
					order={dataPoint.order || i}
					activeDot={dataPoint.activeDot ?? true}
					connectNulls={connectNulls}
				/>
			)
		})
	}, [linesKey, displayMaxToggled, connectNulls, hiddenSeries])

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
		return (
			<ChartContainer
				ref={ref}
				className={cn("h-full w-full absolute aspect-auto bg-card opacity-0 transition-opacity", chartSync.className, {
					"opacity-100": yAxisWidth || hideYAxis,
					"ps-4": hideYAxis,
				})}
			>
				<LineChart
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
							yAxisId="left"
							direction="ltr"
							orientation={chartData.orientation}
							className="tracking-tighter"
							width={yAxisWidth}
							domain={domain ?? [0, max ?? "auto"]}
							ticks={fixedDomainTicks(domain ?? [0, max ?? "auto"])}
							tickFormatter={(value, index) => updateYAxisWidth(tickFormatter(value, index))}
							tickLine={false}
							axisLine={false}
						/>
					)}
					{!hideYAxis && hasRightAxis && (
						<YAxis
							yAxisId="right"
							direction="ltr"
							orientation={chartData.orientation === "left" ? "right" : "left"}
							className="tracking-tighter"
							width={rightAxisWidth}
							domain={domain2 ?? [0, max2 ?? "auto"]}
							ticks={fixedDomainTicks(domain2 ?? [0, max2 ?? "auto"])}
							tickFormatter={tickFormatter2 ?? tickFormatter}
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
								filter={filter}
								hiddenKeys={hiddenKeys}
								truncate={truncate}
							/>
						}
					/>
					{Lines}
					{legend && (
						<ChartLegend
							content={
								<ChartLegendContent
									exclude={hiddenKeys}
									onSeriesToggle={interactiveLegend ? toggleSeries : undefined}
								/>
							}
						/>
					)}
				</LineChart>
			</ChartContainer>
		)
	}, [
		displayData,
		yAxisWidth,
		hasRightAxis,
		filter,
		hiddenKeys,
		Lines,
		XAxis,
		chartSync,
		legend,
		interactiveLegend,
		toggleSeries,
	])
}
