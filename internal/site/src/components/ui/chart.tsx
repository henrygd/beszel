import { useLingui } from "@lingui/react/macro"
import * as React from "react"
import * as RechartsPrimitive from "recharts"
import { chartTimeData, cn, formatNumber } from "@/lib/utils"
import type { ChartTimes } from "@/types"
import { DropdownMenu, DropdownMenuCheckboxItem, DropdownMenuContent, DropdownMenuTrigger } from "./dropdown-menu"
import { Separator } from "./separator"
import { Tooltip, TooltipContent, TooltipTrigger } from "./tooltip"
import type { AxisDomain } from "recharts/types/util/types"
import { timeTicks } from "d3-time"

// Format: { THEME_NAME: CSS_SELECTOR }
const THEMES = { light: "", dark: ".dark" } as const

export type ChartConfig = {
	[k in string]: {
		label?: React.ReactNode
		icon?: React.ComponentType
	} & ({ color?: string; theme?: never } | { color?: never; theme: Record<keyof typeof THEMES, string> })
}

// type ChartContextProps = {
// 	config: ChartConfig
// }

// const ChartContext = React.createContext<ChartContextProps | null>(null)

// function useChart() {
// 	const context = React.useContext(ChartContext)

// 	if (!context) {
// 		throw new Error('useChart must be used within a <ChartContainer />')
// 	}

// 	return context
// }

const ChartContainer = React.forwardRef<
	HTMLDivElement,
	React.ComponentProps<"div"> & {
		// config: ChartConfig
		children: React.ComponentProps<typeof RechartsPrimitive.ResponsiveContainer>["children"]
	}
>(({ id, className, children, ...props }, ref) => {
	const uniqueId = React.useId()
	const chartId = `chart-${id || uniqueId.replace(/:/g, "")}`
	const containerRef = React.useRef<HTMLDivElement>(null)
	React.useImperativeHandle(ref, () => containerRef.current as HTMLDivElement, [])

	// Scroll a tooltip that is taller than its max height with the mouse wheel,
	// since the tooltip itself doesn't receive pointer events.
	React.useEffect(() => {
		const container = containerRef.current
		if (!container) {
			return
		}
		const onWheel = (e: WheelEvent) => {
			// leave pinch / ctrl zoom and horizontal scrolling to the browser
			if (e.ctrlKey || Math.abs(e.deltaX) >= Math.abs(e.deltaY)) {
				return
			}
			const list = container.querySelector<HTMLElement>("[data-tooltip-scroll]")
			if (!list) {
				return
			}
			const delta = e.deltaMode === WheelEvent.DOM_DELTA_LINE ? e.deltaY * 16 : e.deltaY
			const previousTop = list.scrollTop
			list.scrollTop += delta
			// let the page scroll if the tooltip can't scroll (further)
			if (list.scrollTop !== previousTop) {
				e.preventDefault()
			}
		}
		container.addEventListener("wheel", onWheel, { passive: false })
		return () => container.removeEventListener("wheel", onWheel)
	}, [])

	return (
		//<ChartContext.Provider value={{ config }}>
		//</ChartContext.Provider>
		<div
			data-chart={chartId}
			ref={containerRef}
			className={cn(
				"text-xs [&_.recharts-cartesian-axis-tick_text]:fill-muted-foreground [&_.recharts-cartesian-grid_line]:stroke-border/50 [&_.recharts-curve.recharts-tooltip-cursor]:stroke-border [&_.recharts-dot[stroke='#fff']]:stroke-transparent [&_.recharts-layer]:outline-hidden [&_.recharts-polar-grid_[stroke='#ccc']]:stroke-border [&_.recharts-radial-bar-background-sector]:fill-muted [&_.recharts-rectangle.recharts-tooltip-cursor]:fill-muted [&_.recharts-reference-line-line]:stroke-border [&_.recharts-sector[stroke='#fff']]:stroke-transparent [&_.recharts-sector]:outline-hidden [&_.recharts-surface]:outline-hidden",
				className
			)}
			{...props}
		>
			{/* <ChartStyle id={chartId} config={config} /> */}
			<RechartsPrimitive.ResponsiveContainer>{children}</RechartsPrimitive.ResponsiveContainer>
		</div>
	)
})
ChartContainer.displayName = "Chart"

// const ChartStyle = ({ id, config }: { id: string; config: ChartConfig }) => {
// 	const colorConfig = Object.entries(config).filter(([_, config]) => config.theme || config.color)

// 	if (!colorConfig.length) {
// 		return null
// 	}

// 	return (
// 		<style
// 			dangerouslySetInnerHTML={{
// 				__html: Object.entries(THEMES).map(
// 					([theme, prefix]) => `
// ${prefix} [data-chart=${id}] {
// ${colorConfig
// 	.map(([key, itemConfig]) => {
// 		const color = itemConfig.theme?.[theme as keyof typeof itemConfig.theme] || itemConfig.color
// 		return color ? `  --color-${key}: ${color};` : null
// 	})
// 	.join('\n')}
// }
// `
// 				),
// 			}}
// 		/>
// 	)
// }

const ChartTooltip = RechartsPrimitive.Tooltip

/**
 * Max number of items listed in a chart tooltip before the list scrolls. The list's max height
 * (10.875rem) fits this many rows. Touch devices show every item, since they have no mouse wheel.
 */
const TOOLTIP_LIMIT = 10

const ChartTooltipContent = React.forwardRef<
	HTMLDivElement,
	React.ComponentProps<typeof RechartsPrimitive.Tooltip> &
		React.ComponentProps<"div"> & {
			hideLabel?: boolean
			indicator?: "line" | "dot" | "dashed"
			nameKey?: string
			labelKey?: string
			unit?: string
			filter?: string
			/** Series names to leave out, used instead of `filter` when given */
			hiddenKeys?: Set<string>
			contentFormatter?: (item: unknown, key: string) => React.ReactNode | string
			truncate?: boolean
			showTotal?: boolean
			totalLabel?: React.ReactNode
		}
>(
	(
		{
			active,
			payload,
			className,
			indicator = "line",
			hideLabel = false,
			label,
			labelFormatter,
			labelClassName,
			formatter,
			color,
			nameKey,
			labelKey,
			unit,
			filter,
			hiddenKeys,
			itemSorter,
			contentFormatter: content = undefined,
			truncate = false,
			showTotal = false,
			totalLabel,
		},
		ref
	) => {
		// const { config } = useChart()
		const config = {}
		const { t } = useLingui()
		const totalLabelNode = totalLabel ?? t`Total`
		const totalName = typeof totalLabelNode === "string" ? totalLabelNode : t`Total`

		React.useMemo(() => {
			if (hiddenKeys) {
				payload = payload?.filter((item) => !hiddenKeys.has(item.name as string))
			} else if (filter) {
				const filterTerms = filter
					.toLowerCase()
					.split(" ")
					.filter((term) => term.length > 0)
				payload = payload?.filter((item) => {
					const itemName = (item.name as string)?.toLowerCase()
					return filterTerms.some((term) => itemName?.includes(term))
				})
			}
			if (itemSorter) {
				// @ts-expect-error
				payload?.sort(itemSorter)
			}
		}, [itemSorter, payload])

		const totalValueDisplay = React.useMemo(() => {
			if (!showTotal || !payload?.length) {
				return null
			}

			let totalValue = 0
			let hasNumericValue = false

			for (const item of payload) {
				const numericValue = typeof item.value === "number" ? item.value : Number(item.value)
				if (Number.isFinite(numericValue)) {
					totalValue += numericValue
					hasNumericValue = true
				}
			}

			if (!hasNumericValue) {
				return null
			}

			const totalKey = "__total__"
			const totalItem: {
				value: number
				name: string
				dataKey: string
				color: string | undefined
				payload?: unknown
			} = {
				value: totalValue,
				name: totalName,
				dataKey: totalKey,
				color,
			}

			if (content) {
				totalItem.payload = payload[0]?.payload
			}

			if (typeof formatter === "function") {
				return formatter(totalValue, totalName, totalItem, payload.length, totalItem.payload ?? payload[0]?.payload)
			}

			if (content) {
				return content(totalItem, totalKey)
			}

			return `${formatNumber(totalValue)}${unit ?? ""}`
		}, [color, content, formatter, nameKey, payload, showTotal, totalName, unit])

		const tooltipLabel = React.useMemo(() => {
			if (hideLabel || !payload?.length) {
				return null
			}

			const [item] = payload
			const key = `${labelKey || item.name || "value"}`
			const itemConfig = getPayloadConfigFromPayload(config, item, key)
			const value = !labelKey && typeof label === "string" ? label : itemConfig?.label

			if (labelFormatter) {
				return <div className={cn("font-medium", labelClassName)}>{labelFormatter(value, payload)}</div>
			}

			if (!value) {
				return null
			}

			return <div className={cn("font-medium", labelClassName)}>{value}</div>
		}, [label, labelFormatter, payload, hideLabel, labelClassName, config, labelKey])

		if (!active || !payload?.length) {
			return null
		}

		payload = payload.filter((item) => item.value != null)
		if (!payload.length) {
			return null
		}

		// const nestLabel = payload.length === 1 && indicator !== 'dot'
		const nestLabel = false

		return (
			<div
				ref={ref}
				className={cn(
					"grid min-w-28 items-start gap-1.5 rounded-lg border border-border/50 bg-background px-2.5 py-1.5 text-xs shadow-xl",
					className
				)}
			>
				{!nestLabel ? tooltipLabel : null}
				<div className="grid gap-1.5">
					<div
						data-tooltip-scroll
						className={cn(
							"grid gap-1.5",
							payload.length > TOOLTIP_LIMIT &&
								"pointer-fine:max-h-[min(50vh,10.875rem)] pointer-fine:overflow-y-auto [scrollbar-width:thin]"
						)}
					>
						{payload.map((item, index) => {
							const key = `${nameKey || item.name || item.dataKey || "value"}`
							const itemConfig = getPayloadConfigFromPayload(config, item, key)
							const indicatorColor = color || item.payload.fill || item.color

							return (
								<div
									key={item?.name || item.dataKey}
									className={cn(
										"flex w-full items-stretch gap-2 [&>svg]:h-2.5 [&>svg]:w-2.5 [&>svg]:text-muted-foreground",
										indicator === "dot" && "items-center"
									)}
								>
									{formatter && item?.value !== undefined && item.name ? (
										formatter(item.value, item.name, item, index, item.payload)
									) : (
										<>
											{itemConfig?.icon ? (
												<itemConfig.icon />
											) : (
												<div
													className={cn("shrink-0 rounded-[2px] border-border bg-(--color-bg)", {
														"h-2.5 w-2.5": indicator === "dot",
														"w-1": indicator === "line",
														"w-0 border-[1.5px] border-dashed bg-transparent": indicator === "dashed",
														"my-0.5": nestLabel && indicator === "dashed",
													})}
													style={
														{
															"--color-bg": indicatorColor,
															"--color-border": indicatorColor,
														} as React.CSSProperties
													}
												/>
											)}
											<div
												className={cn(
													"flex flex-1 justify-between leading-none gap-2",
													nestLabel ? "items-end" : "items-center"
												)}
											>
												{nestLabel ? tooltipLabel : null}
												<span
													className={cn(
														"text-muted-foreground",
														truncate ? "max-w-40 truncate leading-normal -my-1" : ""
													)}
												>
													{itemConfig?.label || item.name}
												</span>
												{item.value !== undefined && (
													<span className="font-medium text-foreground">
														{content && typeof content === "function"
															? content(item, key)
															: (typeof item.value === "number" ? formatNumber(item.value) : String(item.value)) +
																(unit ? unit : "")}
													</span>
												)}
											</div>
										</>
									)}
								</div>
							)
						})}
					</div>
					{totalValueDisplay ? (
						<>
							<Separator className="mt-0.5" />
							<div className="flex items-center justify-between gap-2 -mt-0.75 font-medium">
								<span className="text-muted-foreground ps-3">{totalLabelNode}</span>
								<span>{totalValueDisplay}</span>
							</div>
						</>
					) : null}
				</div>
			</div>
		)
	}
)
ChartTooltipContent.displayName = "ChartTooltip"

const ChartLegend = RechartsPrimitive.Legend

/** Max number of items listed in a chart legend; the rest are shown in a "+N" tooltip */
const LEGEND_LIMIT = 10
/** Limit for narrow charts, such as two per row, so the legend doesn't take up much of the chart */
const LEGEND_LIMIT_NARROW = 5
const LEGEND_NARROW_WIDTH = 900

const ChartLegendContent = React.forwardRef<
	HTMLDivElement,
	React.ComponentProps<"div"> &
		Pick<RechartsPrimitive.LegendProps, "payload" | "verticalAlign"> & {
			hideIcon?: boolean
			nameKey?: string
			reverse?: boolean
			/** Item names to leave out of the legend */
			exclude?: Set<string>
			/** Width of the chart, passed in by recharts */
			chartWidth?: number
			onSeriesToggle?: (label: string) => void
		}
>(({ className, payload, verticalAlign = "bottom", reverse = false, exclude, chartWidth, onSeriesToggle }, ref) => {
	const items = (reverse ? [...(payload ?? [])].reverse() : (payload ?? [])).filter((item) => !exclude?.has(item.value))
	if (!items.length) {
		return null
	}
	const limit = chartWidth && chartWidth < LEGEND_NARROW_WIDTH ? LEGEND_LIMIT_NARROW : LEGEND_LIMIT
	const overflow = items.slice(limit)

	return (
		<div
			ref={ref}
			className={cn(
				"flex items-center justify-center gap-4 gap-y-1 flex-wrap ps-4",
				verticalAlign === "top" ? "pb-3" : "pt-3",
				className
			)}
		>
			{items.slice(0, limit).map((item) => (
				<ChartLegendItem key={item.value} item={item} onSeriesToggle={onSeriesToggle} />
			))}
			{overflow.length > 0 && <ChartLegendOverflow items={overflow} onSeriesToggle={onSeriesToggle} />}
		</div>
	)
})
ChartLegendContent.displayName = "ChartLegend"

type LegendPayloadItem = NonNullable<RechartsPrimitive.LegendProps["payload"]>[number]

/** "+N" shows the hidden legend items. */
function ChartLegendOverflow({
	items,
	onSeriesToggle,
}: {
	items: LegendPayloadItem[]
	onSeriesToggle?: (label: string) => void
}) {
	// React events bubble through the tooltip portal to the recharts wrapper, which would
	// otherwise treat moving over the (plot-overlapping) tooltip as hovering the chart
	const stopPropagation = (e: React.MouseEvent) => e.stopPropagation()
	const trigger = (
		<button type="button" className="text-muted-foreground hover:text-foreground" onMouseMove={stopPropagation}>
			+{items.length}
		</button>
	)

	if (onSeriesToggle) {
		return (
			<DropdownMenu modal={false}>
				<DropdownMenuTrigger asChild>{trigger}</DropdownMenuTrigger>
				<DropdownMenuContent onMouseMove={stopPropagation}>
					{items.map((item) => (
						<DropdownMenuCheckboxItem
							key={item.value}
							checked={!item.inactive}
							onSelect={(event) => event.preventDefault()}
							onCheckedChange={() => onSeriesToggle(item.value)}
						>
							<ChartLegendItem item={item} />
						</DropdownMenuCheckboxItem>
					))}
				</DropdownMenuContent>
			</DropdownMenu>
		)
	}

	return (
		<Tooltip>
			<TooltipTrigger asChild>{trigger}</TooltipTrigger>
			<TooltipContent className="rounded-lg px-2.5 py-1.5 text-xs shadow-xl" onMouseMove={stopPropagation}>
				<div className="grid gap-1.5 max-h-72 overflow-y-auto">
					{items.map((item) => (
						<ChartLegendItem key={item.value} item={item} />
					))}
				</div>
			</TooltipContent>
		</Tooltip>
	)
}

function ChartLegendItem({
	item,
	onSeriesToggle,
}: {
	item: LegendPayloadItem
	onSeriesToggle?: (label: string) => void
}) {
	const Component = onSeriesToggle ? "button" : "div"
	return (
		<Component
			className={cn("flex items-center gap-1.5 text-muted-foreground", {
				"cursor-pointer rounded-sm hover:text-foreground": onSeriesToggle,
				"opacity-50 line-through": onSeriesToggle && item.inactive,
			})}
			type={onSeriesToggle ? "button" : undefined}
			aria-pressed={onSeriesToggle ? !item.inactive : undefined}
			onClick={onSeriesToggle ? () => onSeriesToggle(item.value) : undefined}
		>
			<div className="h-2 w-2 shrink-0 rounded-[2px]" style={{ backgroundColor: item.color }} />
			<span className="truncate max-w-40" title={item.value}>
				{item.value}
			</span>
		</Component>
	)
}

// Helper to extract item config from a payload.
function getPayloadConfigFromPayload(config: ChartConfig, payload: unknown, key: string) {
	if (typeof payload !== "object" || payload === null) {
		return undefined
	}

	const payloadPayload =
		"payload" in payload && typeof payload.payload === "object" && payload.payload !== null
			? payload.payload
			: undefined

	let configLabelKey: string = key

	if (key in payload && typeof payload[key as keyof typeof payload] === "string") {
		configLabelKey = payload[key as keyof typeof payload] as string
	} else if (
		payloadPayload &&
		key in payloadPayload &&
		typeof payloadPayload[key as keyof typeof payloadPayload] === "string"
	) {
		configLabelKey = payloadPayload[key as keyof typeof payloadPayload] as string
	}

	return configLabelKey in config ? config[configLabelKey] : config[key as keyof typeof config]
}

interface XAxisData {
	el: React.ReactElement
	domain: [number, number]
}

const xAxisCache = new Map<ChartTimes, XAxisData>()

function createXAxisData(chartTime: ChartTimes): XAxisData {
	// console.log("Creating XAxis for", chartTime, new Date())
	const axisEndTime = Date.now() + 500
	const axisEndDate = new Date(axisEndTime)
	const startTime = chartTimeData[chartTime].getOffset(axisEndDate)
	const ticks = timeTicks(startTime, axisEndDate, chartTimeData[chartTime].ticks ?? 12).map((date) => date.getTime())
	const domain: [number, number] = [startTime.getTime(), axisEndTime]

	return {
		domain,
		el: (
			<RechartsPrimitive.XAxis
				dataKey="created"
				domain={domain}
				ticks={ticks}
				allowDataOverflow
				type="number"
				scale="time"
				minTickGap={12}
				tickMargin={8}
				axisLine={false}
				tickFormatter={chartTimeData[chartTime].format}
			/>
		),
	}
}

function xAxis(chartTime: ChartTimes, lastCreated?: number) {
	if (!lastCreated) {
		return null
	}
	const cachedAxis = xAxisCache.get(chartTime)

	const expectedInterval = chartTimeData[chartTime].expectedInterval
	const conservativeEndTime = Date.now() - expectedInterval / 2
	const axisEndTime = Math.max(lastCreated, conservativeEndTime)

	if (cachedAxis && axisEndTime < cachedAxis.domain[1]) {
		return cachedAxis.el
	}

	const axisData = createXAxisData(chartTime)
	xAxisCache.set(chartTime, axisData)
	return axisData.el
}

export {
	ChartContainer,
	ChartTooltip,
	ChartTooltipContent,
	ChartLegend,
	ChartLegendContent,
	xAxis,
	// ChartStyle,
}

const roundFloat = (value: number) => Number(value.toPrecision(12))

/**
 * Four equal intervals for a fixed [0, max] domain (e.g. total memory or disk size), with max as the top tick.
 * Recharts stops one full step before max, which leaves a large gap below the top tick.
 */
export function fixedDomainTicks(domain?: AxisDomain): number[] | undefined {
	if (!Array.isArray(domain)) {
		return undefined
	}
	const [min, max] = domain
	if (min !== 0 || typeof max !== "number" || !(max > 0) || !Number.isFinite(max)) {
		return undefined
	}
	return [0, 1, 2, 3, 4].map((i) => roundFloat((max * i) / 4))
}
