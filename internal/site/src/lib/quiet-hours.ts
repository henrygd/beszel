import type { QuietHoursRecord } from "@/types"

/** Returns the browser's IANA time zone, or an empty string if unavailable. */
export function getBrowserTimeZone(): string {
	try {
		return Intl.DateTimeFormat().resolvedOptions().timeZone || ""
	} catch {
		return ""
	}
}

/**
 * Normalizes a stored quiet hours time zone to match the hub's behavior.
 * Empty, "Local", numeric offsets, non-canonical casing, and invalid time zones
 * resolve to "UTC".
 */
export function resolveDailyTimeZone(timeZone?: string): string {
	if (!timeZone || timeZone === "Local" || /^[+-]/.test(timeZone)) {
		return "UTC"
	}
	try {
		const resolved = new Intl.DateTimeFormat("en-GB", { timeZone }).resolvedOptions().timeZone
		// Reject casing mismatches (e.g. "america/new_york" or "utc") that Intl accepts but Go's LoadLocation rejects
		if (resolved.toLowerCase() === timeZone.toLowerCase() && resolved !== timeZone) {
			return "UTC"
		}
		return timeZone
	} catch {
		return "UTC"
	}
}

function getDatePartsInTimeZone(
	date: Date,
	timeZone: string
): { year: number; month: number; day: number; hour: number; minute: number; second: number } {
	const parts = new Intl.DateTimeFormat("en-GB", {
		timeZone,
		year: "numeric",
		month: "2-digit",
		day: "2-digit",
		hour: "2-digit",
		minute: "2-digit",
		second: "2-digit",
		hourCycle: "h23",
	}).formatToParts(date)
	const read = (type: Intl.DateTimeFormatPartTypes) => Number(parts.find((part) => part.type === type)?.value)
	return {
		year: read("year"),
		month: read("month"),
		day: read("day"),
		hour: read("hour"),
		minute: read("minute"),
		second: read("second"),
	}
}

function getTimeZoneOffsetMs(utcMs: number, timeZone: string): number {
	const { year, month, day, hour, minute, second } = getDatePartsInTimeZone(new Date(utcMs), timeZone)
	return Date.UTC(year, month - 1, day, hour, minute, second) - utcMs
}

function wallClockToIso(
	year: number,
	month: number,
	day: number,
	hours: number,
	minutes: number,
	timeZone: string
): string | null {
	const guessMs = Date.UTC(year, month - 1, day, hours, minutes, 0, 0)
	const first = guessMs - getTimeZoneOffsetMs(guessMs, timeZone)
	const second = guessMs - getTimeZoneOffsetMs(first, timeZone)
	for (const candidate of [first, second]) {
		const parts = getDailyTimeParts(new Date(candidate), timeZone)
		if (parts.hour === hours && parts.minute === minutes) {
			return new Date(candidate).toISOString()
		}
	}
	return null
}

/**
 * Converts an "HH:MM" wall-clock time to an ISO string in the given time zone
 * (or the browser's time zone, falling back to UTC). If the wall-clock time is
 * skipped by a spring-forward transition, the next calendar day is used so the
 * requested hours and minutes are preserved.
 */
export function dailyTimeToIso(time: string, referenceDate = new Date(), timeZone?: string): string {
	const [hours, minutes] = time.split(":").map(Number)
	const resolvedTimeZone = resolveDailyTimeZone(timeZone ?? getBrowserTimeZone())
	const { year, month, day } = getDatePartsInTimeZone(referenceDate, resolvedTimeZone)
	return (
		wallClockToIso(year, month, day, hours, minutes, resolvedTimeZone) ??
		wallClockToIso(year, month, day + 1, hours, minutes, resolvedTimeZone) ??
		new Date(Date.UTC(year, month - 1, day, hours, minutes, 0, 0)).toISOString()
	)
}

/** Returns the hour and minute of the date in the record's time zone (UTC if empty or invalid). */
export function getDailyTimeParts(date: Date, timeZone?: string): { hour: number; minute: number } {
	const resolvedTimeZone = resolveDailyTimeZone(timeZone)
	const parts = new Intl.DateTimeFormat("en-GB", {
		timeZone: resolvedTimeZone,
		hour: "2-digit",
		minute: "2-digit",
		hourCycle: "h23",
	}).formatToParts(date)
	const hour = Number(parts.find((part) => part.type === "hour")?.value)
	const minute = Number(parts.find((part) => part.type === "minute")?.value)
	return { hour, minute }
}

/** Formats a date as an "HH:MM" string in the record's time zone (UTC if empty or invalid). */
export function formatDailyTimeInput(date: Date, timeZone?: string): string {
	const { hour, minute } = getDailyTimeParts(date, timeZone)
	return `${String(hour).padStart(2, "0")}:${String(minute).padStart(2, "0")}`
}

/**
 * Formats the start and end times of a daily quiet hours record, e.g. "10:00 PM - 7:00 AM".
 * Includes the effective time zone when it differs from the browser's time zone (including
 * legacy records evaluated in UTC).
 */
export function formatDailyQuietHours(
	record: Pick<QuietHoursRecord, "start" | "end" | "timezone">,
	locale?: string | string[]
): string {
	const resolvedTimeZone = resolveDailyTimeZone(record.timezone)
	const options: Intl.DateTimeFormatOptions = {
		hour: "numeric",
		minute: "2-digit",
		timeZone: resolvedTimeZone,
	}
	const formatted = `${new Date(record.start).toLocaleTimeString(locale ?? [], options)} - ${new Date(record.end).toLocaleTimeString(locale ?? [], options)}`
	const browserTimeZone = getBrowserTimeZone()
	if (!browserTimeZone || resolvedTimeZone !== browserTimeZone) {
		return `${formatted} (${resolvedTimeZone})`
	}
	return formatted
}

/** Returns whether a quiet hours window is currently active, past, or inactive. */
export function getQuietHoursWindowState(
	record: Pick<QuietHoursRecord, "type" | "start" | "end" | "timezone">,
	now = new Date()
): "active" | "past" | "inactive" {
	if (record.type === "daily") {
		const toMinutes = (date: Date) => {
			const { hour, minute } = getDailyTimeParts(date, record.timezone)
			return hour * 60 + minute
		}
		const startMinutes = toMinutes(new Date(record.start))
		const endMinutes = toMinutes(new Date(record.end))
		const currentMinutes = toMinutes(now)
		const active =
			startMinutes <= endMinutes
				? currentMinutes >= startMinutes && currentMinutes < endMinutes
				: currentMinutes >= startMinutes || currentMinutes < endMinutes
		return active ? "active" : "inactive"
	}
	if (now >= new Date(record.start) && now < new Date(record.end)) {
		return "active"
	}
	return now >= new Date(record.end) ? "past" : "inactive"
}
