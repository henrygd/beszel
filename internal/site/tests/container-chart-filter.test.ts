import { beforeEach, describe, expect, mock, test } from "bun:test"
import { atom } from "nanostores"
import { createElement } from "react"
import { renderToStaticMarkup } from "react-dom/server"

// lib/api needs a browser, and stores only uses pb for the auth record
mock.module("../src/lib/api", () => ({
	pb: { authStore: { isValid: false, record: null } },
	queueUserSettings: mock(),
	sendInBatches: mock(),
}))

// The Bun test runner doesn't transform Lingui macros.
mock.module("@lingui/core/macro", () => ({
	t: (value: string | TemplateStringsArray | { message: string }) =>
		typeof value === "string" ? value : "message" in value ? value.message : value[0],
	plural: (_count: number, forms: { other: string }) => forms.other,
}))

const { useContainerDataPoints } = await import("../src/components/charts/hooks")
const { $containerFilter, $containerStackFilter, $containerStacks } = await import("../src/lib/stores")

const chartConfig = { beszel: { color: "red" }, caddy: { color: "green" }, postgres: { color: "blue" } }

function getDataPoints(filterStore?: typeof $containerFilter) {
	let result: ReturnType<typeof useContainerDataPoints> | undefined
	renderToStaticMarkup(
		createElement(() => {
			result = useContainerDataPoints(chartConfig, (key, data) => data[key], filterStore)
			return null
		})
	)
	return result as ReturnType<typeof useContainerDataPoints>
}

const labels = (result: ReturnType<typeof useContainerDataPoints>) => result.dataPoints.map((point) => point.label)

describe("useContainerDataPoints", () => {
	beforeEach(() => {
		$containerFilter.set("")
		$containerStackFilter.set(new Set())
		$containerStacks.set({ caddy: "web", postgres: "db" })
	})

	test("includes every container without a filter", () => {
		const result = getDataPoints()
		expect(labels(result)).toEqual(["beszel", "caddy", "postgres"])
		expect(result.filteredKeys.size).toBe(0)
	})

	test("leaves out containers that don't match the text filter", () => {
		$containerFilter.set("besz cad")
		const result = getDataPoints()
		expect(labels(result)).toEqual(["beszel", "caddy"])
		expect(result.dataPoints.every((point) => point.opacity === 0.4)).toBe(true)
		expect([...result.filteredKeys]).toEqual(["postgres"])
	})

	test("leaves out containers outside the selected stacks", () => {
		$containerStackFilter.set(new Set(["db"]))
		expect(labels(getDataPoints())).toEqual(["postgres"])
	})

	test("dims every container when nothing matches", () => {
		$containerFilter.set("missing")
		const result = getDataPoints()
		expect(labels(result)).toEqual(["beszel", "caddy", "postgres"])
		expect(result.dataPoints.every((point) => point.opacity === 0.05)).toBe(true)
		expect(result.filteredKeys.size).toBe(3)
	})

	test("ignores the stack filter when using another filter store", () => {
		$containerStackFilter.set(new Set(["db"]))
		expect(labels(getDataPoints(atom("cad")))).toEqual(["caddy"])
	})
})
