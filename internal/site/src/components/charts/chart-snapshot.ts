import { useLayoutEffect, useRef } from "react"
import { xAxis } from "@/components/ui/chart"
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
	visible: boolean
): ChartSnapshot<Sample, Point> {
	// An empty chart needs its first data before there is a plot to observe.
	if (!visible && previous && (previous.data.length > 0 || current.data.length === 0)) {
		return previous
	}
	return { ...current, axis: xAxis(current.chartTime, current.data.at(-1)?.created) }
}

export function useChartSnapshot<Sample extends { created: number }, Point>(
	current: ChartInput<Sample, Point>,
	visible: boolean
) {
	const committed = useRef<ChartSnapshot<Sample, Point> | null>(null)
	const snapshot = getChartSnapshot(committed.current, current, visible)
	useLayoutEffect(() => {
		committed.current = snapshot
	}, [snapshot])
	return snapshot
}
