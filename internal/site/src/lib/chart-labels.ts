/**
 * Names the user gave a chart in the page, stored in the user settings by the title the
 * page gives the chart. They replace the chart's own title and subtitle only for that user.
 */
export interface ChartLabels {
	title?: string
	description?: string
}

/**
 * The names to store from what the user entered: only fields that differ from the chart's
 * own names, trimmed, so clearing a field brings the original back. Returns undefined when
 * nothing is left to store.
 */
export function chartLabelsToStore(
	entered: { title: string; description: string },
	original: { title: string; description?: string }
): ChartLabels | undefined {
	const changed = (value: string, from?: string) => {
		const text = value.trim()
		return text && text !== (from ?? "") ? text : undefined
	}
	const labels: ChartLabels = {}
	const title = changed(entered.title, original.title)
	const description =
		original.description === undefined ? undefined : changed(entered.description, original.description)
	if (title) labels.title = title
	if (description) labels.description = description
	return Object.keys(labels).length ? labels : undefined
}

/**
 * The title and subtitle a chart shows: the user's names where they gave some. A subtitle
 * that is not plain text, such as one with a link, keeps its own content.
 */
export function shownChartLabels<D>(
	title: string,
	description: D,
	labels?: ChartLabels
): { title: string; description: D | string } {
	return {
		title: labels?.title?.trim() || title,
		description: (typeof description === "string" && labels?.description?.trim()) || description,
	}
}
