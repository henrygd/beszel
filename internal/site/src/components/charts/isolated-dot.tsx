import type { ReactElement } from "react"

type IsolatedDotProps = {
	key: string
	cx: number
	cy: number
	stroke: string
	index: number
	points: { y?: number | null }[]
}

/** Recharts sets y to null for points without a value, in both line and area charts. */
const hasValue = (point?: { y?: number | null }) => typeof point?.y === "number" && !Number.isNaN(point.y)

/**
 * Dot renderer that only draws points with no value on either side. Without connectNulls
 * those points have no line segment, so they would otherwise only be visible on hover,
 * for example the first point after a system comes back online.
 */
export function isolatedDot({ key, cx, cy, stroke, index, points }: IsolatedDotProps) {
	if (!hasValue(points[index]) || hasValue(points[index - 1]) || hasValue(points[index + 1])) {
		// recharts renders null fine, but its types require an element
		return null as unknown as ReactElement<SVGElement>
	}
	return <circle key={key} cx={cx} cy={cy} r={2} fill={stroke} />
}
