import { describe, expect, mock, test } from "bun:test"
import {
	createTable,
	getCoreRowModel,
	getExpandedRowModel,
	getGroupedRowModel,
	type ColumnDef,
} from "@tanstack/react-table"

mock.module("@lingui/core/macro", () => ({
	t: (strings: any) => (typeof strings === "string" ? strings : (strings?.message ?? strings?.[0] ?? "")),
	plural: (_count: number, forms: any) => forms.other ?? "",
}))

const { mapGroupedRows, soloGroupingValue } = await import("../src/components/ui/table-grouping")

type Row = { id: string; name: string; stack: string; service: string }

const columns: ColumnDef<Row>[] = [
	{ id: "name", accessorFn: (row) => row.name },
	{ id: "stack", accessorFn: (row) => row.stack, getGroupingValue: (row) => soloGroupingValue(row.stack, row.id) },
	{ id: "service", accessorFn: (row) => row.service, getGroupingValue: (row) => soloGroupingValue(row.service, row.id) },
]

function grouped(data: Row[], grouping: string[]) {
	return createTable<Row>({
		data,
		columns,
		getCoreRowModel: getCoreRowModel(),
		getGroupedRowModel: getGroupedRowModel(),
		getExpandedRowModel: getExpandedRowModel(),
		onStateChange: () => {},
		renderFallbackValue: null,
		state: { grouping, expanded: {}, columnPinning: {}, columnVisibility: {} },
	})
}

function rendered(data: Row[], grouping: string[]) {
	const table = grouped(data, grouping)
	// group rows are reported by their grouping value, plain rows by the row they draw
	return mapGroupedRows(
		table.getRowModel().rows,
		(row) => `row:${row.original.name}`,
		(row) => `group:${row.groupingValue}`
	)
}

describe("mapGroupedRows", () => {
	const data: Row[] = [
		{ id: "a1", name: "shop_web.1.aaa", stack: "shop", service: "web" },
		{ id: "b1", name: "loner", stack: "", service: "" },
	]

	test("a row without a group is drawn as itself, not as a group", () => {
		expect(rendered(data, ["stack"])).toEqual(["group:shop", "row:loner"])
	})

	test("and still is when a second grouping level nests it deeper", () => {
		expect(rendered(data, ["stack", "service"])).toEqual(["group:shop", "row:loner"])
	})

	test("a group counts its containers, not the rows of the groups inside it", () => {
		const table = grouped(
			[
				{ id: "a1", name: "shop_web.1.aaa", stack: "shop", service: "web" },
				{ id: "a2", name: "shop_web.2.bbb", stack: "shop", service: "web" },
				{ id: "a3", name: "shop_api.1.ccc", stack: "shop", service: "api" },
			],
			["stack", "service"]
		)
		const stack = table.getRowModel().rows[0]
		expect(stack.getLeafRows().filter((leaf) => !leaf.getIsGrouped()).length).toBe(3)
	})
})
