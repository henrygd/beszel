import { describe, expect, mock, test } from "bun:test"
import {
	createTable,
	getCoreRowModel,
	getExpandedRowModel,
	getGroupedRowModel,
	getSortedRowModel,
	type SortingState,
} from "@tanstack/react-table"
import type { ContainerRecord } from "../src/types"

mock.module("@lingui/core/macro", () => ({
	t: (strings: any) => (typeof strings === "string" ? strings : (strings?.message ?? strings?.[0] ?? "")),
	plural: (_count: number, forms: any) => forms.other ?? "",
}))

const { containerChartCols } = await import("../src/components/containers-table/containers-table-columns")
const { ContainerHealth } = await import("../src/lib/enums")
const { $allSystemsById } = await import("../src/lib/stores")

const ctr = (id: string, name: string, stack: string, cpu: number, health: number, updated = 1): ContainerRecord =>
	({
		id,
		name,
		stack,
		cpu,
		health,
		updated,
		system: "s1",
		image: "",
		ports: "",
		memory: 0,
		net: 0,
		status: "",
	}) as ContainerRecord

function groupedRows(data: ContainerRecord[], sorting: SortingState = [{ id: "name", desc: false }]) {
	const table = createTable<ContainerRecord>({
		data,
		columns: containerChartCols,
		// same as in containers-table.tsx
		defaultColumn: { sortUndefined: "last", aggregatedCell: undefined, aggregationFn: undefined },
		getCoreRowModel: getCoreRowModel(),
		getGroupedRowModel: getGroupedRowModel(),
		getSortedRowModel: getSortedRowModel(),
		getExpandedRowModel: getExpandedRowModel(),
		onStateChange: () => {},
		renderFallbackValue: null,
		state: { grouping: ["stack"], sorting, expanded: {}, columnPinning: {}, columnVisibility: {} },
	})
	return table.getRowModel().rows
}

describe("containers grouped by stack", () => {
	const data = [
		ctr("a1", "immich-server", "immich", 1.5, ContainerHealth.Healthy, 10),
		ctr("a2", "immich-ml", "immich", 2.5, ContainerHealth.Starting, 30),
		ctr("b1", "zz-solo", "", 3, ContainerHealth.Unhealthy),
		ctr("c1", "aa-solo", "", 1, ContainerHealth.None),
	]

	test("containers without a stack stay apart instead of forming one group", () => {
		const rows = groupedRows(data)
		expect(rows.map((row) => [row.original.stack || row.original.name, row.subRows.length])).toEqual([
			["aa-solo", 1],
			["immich", 2],
			["zz-solo", 1],
		])
	})

	test("memory % is the usage of the limit, and undefined without one", () => {
		const limited = { ...ctr("a1", "limited", "", 1, ContainerHealth.None), memory: 128, memLimit: 512 * 1024 * 1024 }
		const rows = groupedRows([limited, ctr("a2", "unlimited", "", 1, ContainerHealth.None)])
		expect(rows.map((row) => row.subRows[0].getValue("memoryPct"))).toEqual([25, undefined])
	})

	test("stack rows aggregate their containers", () => {
		const stack = groupedRows(data).find((row) => row.original.stack === "immich")
		expect(stack?.getValue("cpu")).toBe(4)
		expect(stack?.getValue("updated")).toBe(30)
		// starting is worse than healthy
		expect(stack?.getValue("health")).toBe(ContainerHealth.Starting)
	})

	test("stacks sort by their totals", () => {
		// cpu inverts sorting, so ascending puts the highest first
		const rows = groupedRows(data, [{ id: "cpu", desc: false }])
		expect(rows.map((row) => row.original.stack || row.original.name)).toEqual(["immich", "zz-solo", "aa-solo"])
	})

	test("stacks sort by columns that have no total", () => {
		const mixed = [
			{ ...ctr("a1", "zzz-server", "immich", 0, 0), image: "b", status: "Up 2 hours" },
			{ ...ctr("b1", "aa-solo", "", 0, 0), image: "c", status: "Up 3 days" },
			{ ...ctr("c1", "zz-solo", "", 0, 0), image: "a", status: "Up 5 minutes" },
		]
		const order = (id: string, desc: boolean) =>
			groupedRows(mixed, [{ id, desc }]).map((row) => row.original.stack || row.original.name)
		expect(order("name", false)).toEqual(["aa-solo", "immich", "zz-solo"])
		expect(order("name", true)).toEqual(["zz-solo", "immich", "aa-solo"])
		// same system, so by the name shown
		expect(order("system", false)).toEqual(["aa-solo", "immich", "zz-solo"])
		expect(order("image", false)).toEqual(["zz-solo", "immich", "aa-solo"])
		// status inverts sorting, so ascending puts the longest running first
		expect(order("status", false)).toEqual(["aa-solo", "immich", "zz-solo"])
	})

	test("stacks on multiple systems keep their place when the data order changes", () => {
		const previousSystems = $allSystemsById.get()
		$allSystemsById.set({
			s1: { id: "s1", name: "alpha" },
			s2: { id: "s2", name: "mid" },
			s3: { id: "s3", name: "zulu" },
		} as unknown as typeof previousSystems)
		try {
			const mixed = [
				{ ...ctr("a1", "agent-1", "monitoring", 0, 0), system: "s1", image: "a", status: "Up 5 days" },
				{ ...ctr("b1", "web", "web", 0, 0), system: "s2", image: "b", status: "Up 3 days" },
				// same image and status as web
				{ ...ctr("c1", "proxy", "", 0, 0), system: "s2", image: "b", status: "Up 3 days" },
				{ ...ctr("d1", "agent-3", "monitoring", 0, 0), system: "s3", image: "z", status: "Up 1 minute" },
			]
			const order = (data: ContainerRecord[], id: string) =>
				groupedRows(data, [{ id, desc: false }]).map((row) => row.original.stack || row.original.name)
			for (const data of [mixed, [...mixed].reverse()]) {
				expect(order(data, "system")).toEqual(["monitoring", "proxy", "web"])
				expect(order(data, "image")).toEqual(["monitoring", "proxy", "web"])
				// status inverts sorting, which also reverses the names of equal rows
				expect(order(data, "status")).toEqual(["monitoring", "web", "proxy"])
			}
		} finally {
			$allSystemsById.set(previousSystems)
		}
	})
})
