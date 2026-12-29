import { describe, expect, test } from "bun:test"
import { getContainerColors } from "../src/lib/container-colors"

const names = ["traefik", "grafana", "postgres", "redis", "jellyfin"]
const longRunning = names.map((name): [string, number] => [name, 60])

function expectSameColors(colors: Map<string, string>) {
	const expected = getContainerColors(new Map(longRunning))
	for (const name of names) {
		expect(colors.get(name)).toBe(expected.get(name) as string)
	}
}

describe("getContainerColors", () => {
	test("does not depend on the order of the containers", () => {
		expectSameColors(getContainerColors(new Map([...longRunning].reverse())))
	})

	test("keeps the colors of long-running containers when many temporary ones are added", () => {
		const temporary = Array.from({ length: 200 }, (_, i): [string, number] => [`a-test-${i}`, 1])
		expectSameColors(getContainerColors(new Map([...temporary, ...longRunning])))
	})

	test("only reuses colors once all 24 are taken", () => {
		const colors = (count: number) =>
			new Set(getContainerColors(new Map(Array.from({ length: count }, (_, i) => [`app-${i}`, 1]))).values())
		expect(colors(24).size).toBe(24)
		expect(colors(25).size).toBe(24)
	})
})
