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

type ChartSnapshot<Sample, Point> = ChartInput<Sample, Point> & { axis: ReturnType<typeof xAxis> }

export function getChartSnapshot<Sample extends { created: number }, Point>(
	previous: ChartSnapshot<Sample, Point> | null,
	current: ChartInput<Sample, Point>,
	intersecting: boolean,
	pageVisible = true
): ChartSnapshot<Sample, Point> {
	// Nothing can be seen in a hidden tab, so don't draw a first plot there either.
	if (!pageVisible) {
		return previous ?? { ...current, data: [], axis: xAxis(current.chartTime, undefined) }
	}
	// An empty chart needs its first data before there is a plot to observe.
	if (!intersecting && previous && (previous.data.length > 0 || current.data.length === 0)) {
		return previous
	}
	return { ...current, axis: xAxis(current.chartTime, current.data.at(-1)?.created) }
}

/**
 * Returns what a chart should display. While the chart is scrolled offscreen or the tab is hidden,
 * it keeps the last displayed snapshot so incoming samples don't redraw a plot nobody can see.
 * Hidden tabs still receive data every second, and redrawing there only wastes CPU (#2909).
 */
export function useChartSnapshot<Sample extends { created: number }, Point>(
	current: ChartInput<Sample, Point>,
	intersecting: boolean
) {
	const pageVisible = useDocumentVisible()
	const committed = useRef<ChartSnapshot<Sample, Point> | null>(null)
	const snapshot = getChartSnapshot(committed.current, current, intersecting, pageVisible)
	useLayoutEffect(() => {
		committed.current = snapshot
	}, [snapshot])
	return snapshot
}
