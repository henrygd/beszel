import { type ReactNode, useMemo } from "react"
import { CartesianGrid, Line, LineChart, ReferenceLine, YAxis } from "recharts"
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
	/** Unique key when several data points share a label, e.g. segments of one line */
	id?: string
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
	/** Set to false to leave the data point out of the legend, e.g. later segments of one line */
	legend?: boolean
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
	itemSorter,
	showTotal = false,
	reverseStackOrder = false,
	hideYAxis = false,
	filter,
	hiddenKeys,
	truncate = false,
	chartProps,
	connectNulls,
	markers,
	tooltipNote,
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
	/** Times in Unix ms marked with a dashed line in the destructive color, e.g. failed runs */
	markers?: number[]
	/** Extra tooltip line for the hovered row */
	// biome-ignore lint/suspicious/noExplicitAny: row type depends on the chart's data
	tooltipNote?: (row: any) => ReactNode
}) {
	const { yAxisWidth, updateYAxisWidth } = useYAxisWidth()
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
					return `${d.id ?? d.label}:${d.color}:${d.strokeOpacity}:${d.order}:${d.activeDot}:${dot}:${d.yAxisId}:${d.strokeDasharray}`
				})
				.join("\0"),
		[displayPoints]
	)

	// Charts without values still show their markers, e.g. when every speedtest run failed. An "auto"
	// domain has no ticks then, so the axis width would never be measured; use a fixed domain instead.
	const hasValues = useMemo(() => hasChartValues(displayData, displayPoints), [displayData, linesKey])
	const leftDomain: AxisDomain = hasValues ? (domain ?? [0, max ?? "auto"]) : [0, 100]

	const Lines = useMemo(() => {
		return displayPoints?.map((dataPoint, i) => {
			let { color } = dataPoint
			if (typeof color === "number") {
				color = `var(--chart-${color})`
			}
			return (
				<Line
					key={dataPoint.id ?? dataPoint.label}
					legendType={dataPoint.legend === false ? "none" : undefined}
					yAxisId={dataPoint.yAxisId ?? "left"}
					dataKey={dataPoint.dataKey}
					name={dataPoint.label}
					type="monotoneX"
					// recharts' default dots are white with a colored outline; fill them like isolatedDot
					dot={
						dataPoint.dot === true
							? { r: 2, fill: color, stroke: color }
							: (dataPoint.dot ?? (connectNulls ? false : isolatedDot))
					}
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
	}, [linesKey, displayMaxToggled, connectNulls])

	return useMemo(() => {
		if (displayData.length === 0) {
			return null
		}
		if (!hasValues && !markers?.length) {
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
							domain={leftDomain}
							ticks={fixedDomainTicks(leftDomain)}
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
					{markers?.map((time) => (
						<ReferenceLine
							key={time}
							x={time}
							yAxisId="left"
							// inline, since ChartContainer styles reference lines with the border color
							style={{ stroke: "var(--destructive)" }}
							strokeDasharray="3 3"
							// a marker can fall just outside the visible time span
							ifOverflow="hidden"
						/>
					))}
					<ChartTooltip
						animationEasing="ease-out"
						animationDuration={150}
						// Keep rows without values, e.g. a failed run, so their note can show.
						// ChartTooltipContent drops the empty values itself.
						filterNull={!tooltipNote}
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
								note={tooltipNote}
							/>
						}
					/>
					{Lines}
					{legend && <ChartLegend content={<ChartLegendContent exclude={hiddenKeys} />} />}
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
		markers,
		tooltipNote,
		hasValues,
	])
}
