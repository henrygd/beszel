import { expect, test } from "bun:test"
import { chartLabelsToStore, shownChartLabels } from "./chart-labels"

const original = { title: "CPU Usage", description: "Average system-wide CPU utilization" }

test("only names that differ from the chart's own are stored, trimmed", () => {
	expect(chartLabelsToStore({ title: " Processor ", description: original.description }, original)).toEqual({
		title: "Processor",
	})
	expect(chartLabelsToStore({ title: "", description: "Host CPU" }, original)).toEqual({ description: "Host CPU" })
})

test("clearing every field, or setting it back, stores nothing", () => {
	expect(chartLabelsToStore({ title: " ", description: "" }, original)).toBeUndefined()
	expect(chartLabelsToStore({ title: "CPU Usage", description: original.description }, original)).toBeUndefined()
})

test("a subtitle that cannot be renamed is never stored", () => {
	expect(chartLabelsToStore({ title: "", description: "Host CPU" }, { title: "CPU Usage" })).toBeUndefined()
})

test("a chart shows the user's names, and its own where they gave none", () => {
	expect(shownChartLabels("CPU Usage", "Average", { title: "Processor" })).toEqual({
		title: "Processor",
		description: "Average",
	})
	expect(shownChartLabels("CPU Usage", "Average", { description: " Host CPU " })).toEqual({
		title: "CPU Usage",
		description: "Host CPU",
	})
	expect(shownChartLabels("CPU Usage", "Average")).toEqual({ title: "CPU Usage", description: "Average" })
})

test("a subtitle that is not plain text keeps its own content", () => {
	const node = { type: "a" }
	expect(shownChartLabels("Disk", node, { description: "Mine" }).description).toBe(node)
})
