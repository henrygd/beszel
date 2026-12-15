import { describe, expect, test } from "bun:test"
import {
	describeSpeedtestSchedule,
	getSpeedtestScheduleGaps,
	getSpeedtestServerLabel,
	normalizeSpeedtestSchedule,
} from "../src/lib/speedtest-utils"

describe("normalizeSpeedtestSchedule", () => {
	test("collapses whitespace", () => {
		expect(normalizeSpeedtestSchedule("  0 \t*/6  * * *\n")).toBe("0 */6 * * *")
	})
})

describe("getSpeedtestScheduleGaps", () => {
	test("returns the shortest and longest gap in minutes", () => {
		expect(getSpeedtestScheduleGaps("*/15 * * * *")).toEqual({ min: 15, max: 15 })
		expect(getSpeedtestScheduleGaps("@hourly")).toEqual({ min: 60, max: 60 })
		expect(getSpeedtestScheduleGaps("0 */6 * * *")).toEqual({ min: 360, max: 360 })
		// Weekdays only: Friday to Monday is three days.
		expect(getSpeedtestScheduleGaps("30 3 * * 1-5")).toEqual({ min: 1440, max: 3 * 1440 })
		// 23:55 and 00:05 the next day are 10 minutes apart.
		expect(getSpeedtestScheduleGaps("5,55 0,23 * * *")?.min).toBe(10)
		expect(getSpeedtestScheduleGaps("* * * * *")?.min).toBe(1)
	})

	test("returns null for invalid schedules and schedules that never run", () => {
		for (const expr of ["", "0 * * *", "60 * * * *", "5/2 * * * *", "1-2-3 * * * *", "a * * * *", "0 0 30 2 *"]) {
			expect(getSpeedtestScheduleGaps(expr)).toBeNull()
		}
		// A leap day still runs within the checked period.
		expect(getSpeedtestScheduleGaps("0 0 29 2 *")).not.toBeNull()
	})
})

describe("getSpeedtestServerLabel", () => {
	test("shows name and location, and the ID only when the name is unknown", () => {
		expect(getSpeedtestServerLabel({ server_id: 42, server_name: "Example", server_location: "Amsterdam" })).toBe(
			"Example — Amsterdam"
		)
		expect(getSpeedtestServerLabel({ server_id: 42, server_name: "", server_location: "" })).toBe("#42")
		expect(getSpeedtestServerLabel({ server_id: 0, server_name: "Example", server_location: "" })).toBe("Example")
		expect(getSpeedtestServerLabel({ server_id: 0, server_name: "", server_location: "" })).toBe("")
	})

	test("appends a non-default interface", () => {
		expect(
			getSpeedtestServerLabel({
				server_id: 42,
				server_name: "Example",
				server_location: "Amsterdam",
				interface: "eth1",
			})
		).toBe("Example — Amsterdam (eth1)")
		expect(getSpeedtestServerLabel({ server_id: 42, server_name: "", server_location: "", interface: "eth1" })).toBe(
			"#42 (eth1)"
		)
		expect(getSpeedtestServerLabel({ server_id: 0, server_name: "", server_location: "", interface: "eth1" })).toBe("")
	})
})

describe("describeSpeedtestSchedule", () => {
	test("describes common schedules", () => {
		expect(describeSpeedtestSchedule("*/15 * * * *")).toEqual({ kind: "minutes", step: 15, start: 0, days: "all" })
		expect(describeSpeedtestSchedule("12,42 * * * *")).toEqual({ kind: "minutes", step: 30, start: 12, days: "all" })
		expect(describeSpeedtestSchedule("5 * * * *")).toEqual({ kind: "hours", step: 1, start: 0, minute: 5, days: "all" })
		expect(describeSpeedtestSchedule("@hourly")).toEqual({ kind: "hours", step: 1, start: 0, minute: 0, days: "all" })
		expect(describeSpeedtestSchedule("5 */6 * * *")).toEqual({
			kind: "hours",
			step: 6,
			start: 0,
			minute: 5,
			days: "all",
		})
		expect(describeSpeedtestSchedule("5 1-23/2 * * *")).toEqual({
			kind: "hours",
			step: 2,
			start: 1,
			minute: 5,
			days: "all",
		})
		expect(describeSpeedtestSchedule("5 3-23/6 * * *")?.kind).toBe("times")
		expect(describeSpeedtestSchedule("30 3 * * *")).toEqual({ kind: "times", times: [[3, 30]], days: "all" })
		expect(describeSpeedtestSchedule("@daily")).toEqual({ kind: "times", times: [[0, 0]], days: "all" })
		expect(describeSpeedtestSchedule("0 8,20 * * 1-5")).toEqual({
			kind: "times",
			times: [
				[8, 0],
				[20, 0],
			],
			days: "weekdays",
		})
		expect(describeSpeedtestSchedule("0 9 * * 0,6")?.days).toBe("weekends")
		expect(describeSpeedtestSchedule("@weekly")).toEqual({ kind: "times", times: [[0, 0]], days: [0] })
		expect(describeSpeedtestSchedule("0 9 * * 1,3")?.days).toEqual([1, 3])
	})

	test("returns null for invalid or complex schedules", () => {
		for (const expr of ["", "nope", "0 0 1 * *", "0 0 * 6 *", "0 1,2,3,4,5 * * *", "7,8 * * * *", "0 1,5 * * *,"]) {
			expect(describeSpeedtestSchedule(expr)).toBeNull()
		}
	})
})
