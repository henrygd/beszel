import type { SpeedtestRecord } from "@/types"

/** Shortest allowed time between scheduled runs in minutes, matching the hub's validation. */
export const MIN_SPEEDTEST_GAP = 15

/** Cron macros supported by the hub, from PocketBase's cron package. */
const CRON_MACROS: Record<string, string> = {
	"@yearly": "0 0 1 1 *",
	"@annually": "0 0 1 1 *",
	"@monthly": "0 0 1 * *",
	"@weekly": "0 0 * * 0",
	"@daily": "0 0 * * *",
	"@midnight": "0 0 * * *",
	"@hourly": "0 * * * *",
}

/** Four years plus a week, so leap days and date-and-weekday combinations show up. */
const SCHEDULE_CHECK_DAYS = 4 * 366 + 7

/** Collapse whitespace like the hub does before storing a schedule. */
export function normalizeSpeedtestSchedule(expr: string) {
	return expr.trim().split(/\s+/).join(" ")
}

/** Parse one cron field into its allowed values, or null if it is invalid. Mirrors PocketBase. */
function parseCronField(field: string, min: number, max: number): Set<number> | null {
	const values = new Set<number>()
	const int = (s: string) => (/^\d+$/.test(s) ? Number(s) : Number.NaN)
	for (const part of field.split(",")) {
		const [range, stepStr, ...rest] = part.split("/")
		if (rest.length) return null
		const step = stepStr === undefined ? 1 : int(stepStr)
		if (!(step >= 1 && step <= max)) return null
		let lo: number
		let hi: number
		if (range === "*") {
			lo = min
			hi = max
		} else {
			const bounds = range.split("-")
			if (bounds.length > 2 || (bounds.length === 1 && step !== 1)) return null
			lo = int(bounds[0])
			hi = bounds.length === 2 ? int(bounds[1]) : lo
			if (!(lo >= min && lo <= max && hi >= lo && hi <= max)) return null
		}
		for (let i = lo; i <= hi; i += step) values.add(i)
	}
	return values
}

interface ScheduleGaps {
	/** Shortest time between runs in minutes, or MIN_SPEEDTEST_GAP for a schedule that runs once. */
	min: number
	/** Longest time between runs in minutes, or 0 for a schedule that runs once. */
	max: number
}

/** The allowed values of each cron field. */
interface ParsedSchedule {
	minutes: Set<number>
	hours: Set<number>
	days: Set<number>
	months: Set<number>
	weekdays: Set<number>
}

/** Parse a cron expression or macro like the hub does, or return null if it is invalid. */
function parseSpeedtestSchedule(expr: string): ParsedSchedule | null {
	const normalized = normalizeSpeedtestSchedule(expr)
	const fields = (CRON_MACROS[normalized] ?? normalized).split(" ")
	if (fields.length !== 5) return null
	const minutes = parseCronField(fields[0], 0, 59)
	const hours = parseCronField(fields[1], 0, 23)
	const days = parseCronField(fields[2], 1, 31)
	const months = parseCronField(fields[3], 1, 12)
	const weekdays = parseCronField(fields[4], 0, 6)
	if (!minutes || !hours || !days || !months || !weekdays) return null
	return { minutes, hours, days, months, weekdays }
}

const gapsCache = new Map<string, ScheduleGaps | null>()

/**
 * Shortest and longest time between runs of a cron schedule, or null if the schedule is
 * invalid or never runs. Like the hub, a run must match both the date and the weekday.
 */
export function getSpeedtestScheduleGaps(expr: string): ScheduleGaps | null {
	const normalized = normalizeSpeedtestSchedule(expr)
	if (gapsCache.has(normalized)) return gapsCache.get(normalized) ?? null
	let gaps: ScheduleGaps | null = null
	const parsed = parseSpeedtestSchedule(normalized)
	if (parsed) {
		const { minutes, hours, days, months, weekdays } = parsed
		const times: number[] = []
		for (const h of hours) for (const m of minutes) times.push(h * 60 + m)
		times.sort((a, b) => a - b)
		let prev = 0
		let runs = 0
		let min = MIN_SPEEDTEST_GAP
		let max = 0
		const day = new Date(Date.UTC(2000, 0, 1))
		for (let i = 0; i < SCHEDULE_CHECK_DAYS; i++, day.setUTCDate(day.getUTCDate() + 1)) {
			if (!days.has(day.getUTCDate()) || !months.has(day.getUTCMonth() + 1) || !weekdays.has(day.getUTCDay())) {
				continue
			}
			for (const t of times) {
				const at = i * 1440 + t
				if (runs > 0) {
					const gap = at - prev
					min = runs === 1 ? gap : Math.min(min, gap)
					max = Math.max(max, gap)
				}
				prev = at
				runs++
			}
		}
		if (runs) gaps = { min, max }
	}
	gapsCache.set(normalized, gaps)
	return gaps
}

/** A random minute past the hour for a new speedtest's default schedule. */
export function randomScheduleMinute() {
	return Math.floor(Math.random() * 60)
}

/**
 * Label for the server a speedtest uses: its name and location. For automatic
 * speedtests this is the server of the latest run. Falls back to the ID only for
 * a pinned server whose name is unknown, e.g. one created through the API.
 * A non-default interface is appended so tests of one server can be told apart.
 */
export function getSpeedtestServerLabel(
	speedtest: Pick<SpeedtestRecord, "server_id" | "server_name" | "server_location"> &
		Partial<Pick<SpeedtestRecord, "interface">>
) {
	let name = [speedtest.server_name, speedtest.server_location].filter(Boolean).join(" — ")
	if (!name && speedtest.server_id) name = `#${speedtest.server_id}`
	return name && speedtest.interface ? `${name} (${speedtest.interface})` : name
}

/** Days of the week a described schedule runs on: every day, Monday to Friday, weekends, or a list (0 is Sunday). */
export type ScheduleDays = "all" | "weekdays" | "weekends" | number[]

/**
 * A schedule in a form that reads as plain text. Times are in the agent's local time.
 * - minutes: every `step` minutes, at `start` minutes past the hour and every step after
 * - hours: every `step` hours at `minute` past, from `start` o'clock and every step after
 * - times: at each [hour, minute] in `times`
 */
export type ScheduleDescription =
	| { kind: "minutes"; step: number; start: number; days: ScheduleDays }
	| { kind: "hours"; step: number; start: number; minute: number; days: ScheduleDays }
	| { kind: "times"; times: [number, number][]; days: ScheduleDays }

/** Most run times a description lists before it falls back to the cron expression. */
const MAX_DESCRIBED_TIMES = 4

/**
 * Returns the start and step if the values repeat evenly through a range of `size`
 * values from 0, e.g. {5, 35} in 60 minutes is every 30 starting at 5.
 */
function evenStep(values: Set<number>, size: number): { start: number; step: number } | undefined {
	const sorted = [...values].sort((a, b) => a - b)
	const step = sorted.length > 1 ? sorted[1] - sorted[0] : size
	const start = sorted[0]
	if (size % step !== 0 || start >= step || sorted.length !== size / step) return
	return sorted.every((v, i) => v === start + i * step) ? { start, step } : undefined
}

/**
 * Describes common schedules for display, or returns null for one that is invalid or
 * too complex to read well, such as one limited to certain dates or months.
 */
export function describeSpeedtestSchedule(expr: string): ScheduleDescription | null {
	const parsed = parseSpeedtestSchedule(expr)
	if (!parsed || parsed.days.size !== 31 || parsed.months.size !== 12) return null
	const { minutes, hours, weekdays } = parsed
	const weekdayList = [...weekdays].sort((a, b) => a - b)
	let days: ScheduleDays = weekdayList
	if (weekdays.size === 7) days = "all"
	else if (weekdayList.join() === "1,2,3,4,5") days = "weekdays"
	else if (weekdayList.join() === "0,6") days = "weekends"

	const minuteStep = evenStep(minutes, 60)
	if (hours.size === 24 && minuteStep && minutes.size > 1) {
		return { kind: "minutes", ...minuteStep, days }
	}
	const hourStep = evenStep(hours, 24)
	// A few runs that don't start at midnight read better as times, e.g. "At 08:00 and 20:00".
	if (minutes.size === 1 && hourStep && hours.size > 1 && (hourStep.start === 0 || hours.size > MAX_DESCRIBED_TIMES)) {
		return { kind: "hours", ...hourStep, minute: [...minutes][0], days }
	}
	if (minutes.size * hours.size > MAX_DESCRIBED_TIMES) return null
	const times: [number, number][] = []
	for (const h of [...hours].sort((a, b) => a - b)) {
		for (const m of [...minutes].sort((a, b) => a - b)) times.push([h, m])
	}
	return { kind: "times", times, days }
}
