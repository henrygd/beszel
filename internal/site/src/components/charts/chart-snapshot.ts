import { useLayoutEffect, useRef } from "react"
import { xAxis } from "@/components/ui/chart"
import { useDocumentVisible } from "@/lib/use-document-visible"
import type { ChartTimes } from "@/types"

type ChartInput<Sample, Point> = {
	data: Sample[]
	points: Point[] | undefined
	maxToggled: boolean | undefined
	chartTime: ChartTimes
}

type ChartSnapshot<Sample, Point> = ChartInput<Sample, Point> & {
	axis: ReturnType<typeof xAxis>
	/** The unclipped data the displayed data was taken from */
	source: Sample[]
}

/** Drop samples before the axis start, keeping one so the line still enters from the left edge.
 * Recharts computes the y-axis domain from every sample, so offscreen values would otherwise set the scale. */
function clipToAxis<Sample extends { created: number }>(data: Sample[], axis: ReturnType<typeof xAxis>) {
	const start = (axis?.props as { domain?: [number, number] } | undefined)?.domain?.[0]
	if (start === undefined) {
		return data
	}
	const first = data.findIndex((sample) => sample.created >= start)
	// -1: nothing reaches the axis yet; 0 or 1: at most the lead-in sample is offscreen
	return first <= 1 ? data : data.slice(first - 1)
}

export function getChartSnapshot<Sample extends { created: number }, Point>(
	previous: ChartSnapshot<Sample, Point> | null,
	current: ChartInput<Sample, Point>,
	visible: boolean
): ChartSnapshot<Sample, Point> {
	// An empty chart needs its first data before there is a plot to observe.
	if (!visible && previous && (previous.data.length > 0 || current.data.length === 0)) {
		return previous
	}
	const axis = xAxis(current.chartTime, current.data.at(-1)?.created)
	// Reuse the clipped array while its inputs are unchanged so memoized charts don't re-render
	const data =
		previous && previous.source === current.data && previous.axis === axis
			? previous.data
			: clipToAxis(current.data, axis)
	return { ...current, data, source: current.data, axis }
}

/**
 * Returns what a chart should display. While the chart is scrolled offscreen or the tab is hidden,
 * it keeps the last displayed snapshot so incoming samples don't redraw a plot nobody can see.
 * Hidden tabs still receive data every second, and redrawing there only builds up garbage (#2909).
 */
export function useChartSnapshot<Sample extends { created: number }, Point>(
	current: ChartInput<Sample, Point>,
	intersecting: boolean
) {
	const pageVisible = useDocumentVisible()
	const committed = useRef<ChartSnapshot<Sample, Point> | null>(null)
	const snapshot = getChartSnapshot(committed.current, current, intersecting && pageVisible)
	useLayoutEffect(() => {
		committed.current = snapshot
	}, [snapshot])
	return snapshot
}
