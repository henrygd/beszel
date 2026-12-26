import { describe, expect, test } from "bun:test"

import {
	dailyTimeToIso,
	formatDailyQuietHours,
	formatDailyTimeInput,
	getBrowserTimeZone,
	getDailyTimeParts,
	getQuietHoursWindowState,
	resolveDailyTimeZone,
} from "@/lib/quiet-hours"

// America/New_York and Europe/Paris observe DST; 2027 transitions:
// New York: spring forward 2027-03-14 (02:00 -> 03:00), fall back 2027-11-07 (02:00 -> 01:00)
// Paris:    spring forward 2027-03-28, fall back 2027-10-31

describe("resolveDailyTimeZone", () => {
	test("keeps valid IANA time zones", () => {
		expect(resolveDailyTimeZone("America/New_York")).toBe("America/New_York")
		expect(resolveDailyTimeZone("Europe/Paris")).toBe("Europe/Paris")
		expect(resolveDailyTimeZone("UTC")).toBe("UTC")
	})

	test("resolves empty, Local, numeric offsets, wrong casing, and invalid values to UTC", () => {
		expect(resolveDailyTimeZone(undefined)).toBe("UTC")
		expect(resolveDailyTimeZone("")).toBe("UTC")
		expect(resolveDailyTimeZone("Local")).toBe("UTC")
		expect(resolveDailyTimeZone("Mars/Olympus")).toBe("UTC")
		expect(resolveDailyTimeZone("+05:30")).toBe("UTC")
		expect(resolveDailyTimeZone("-04:00")).toBe("UTC")
		expect(resolveDailyTimeZone("america/new_york")).toBe("UTC")
		expect(resolveDailyTimeZone("utc")).toBe("UTC")
	})
})

describe("getQuietHoursWindowState (daily, DST)", () => {
	// Saved 22:00-07:00 in New York during winter (EST, UTC-5)
	const winterSaved = {
		type: "daily" as const,
		start: "2027-01-02T03:00:00Z", // 22:00 EST
		end: "2027-01-02T12:00:00Z", // 07:00 EST
		timezone: "America/New_York",
	}

	test("spring forward keeps 22:00 start (active at 22:30 EDT)", () => {
		// Buggy UTC-only logic would shift the start to 23:00 EDT and report inactive
		expect(getQuietHoursWindowState(winterSaved, new Date("2027-03-15T22:30:00-04:00"))).toBe("active")
	})

	test("spring forward keeps 07:00 end (inactive at 07:30 EDT)", () => {
		// Buggy UTC-only logic would shift the end to 08:00 EDT and report active
		expect(getQuietHoursWindowState(winterSaved, new Date("2027-03-15T07:30:00-04:00"))).toBe("inactive")
	})

	test("inactive before start after spring forward (21:30 EDT)", () => {
		expect(getQuietHoursWindowState(winterSaved, new Date("2027-03-15T21:30:00-04:00"))).toBe("inactive")
	})

	test("active inside the window after spring forward (03:00 EDT)", () => {
		expect(getQuietHoursWindowState(winterSaved, new Date("2027-03-16T03:00:00-04:00"))).toBe("active")
	})

	// Saved 22:00-07:00 in New York during summer (EDT, UTC-4)
	const summerSaved = {
		type: "daily" as const,
		start: "2027-07-02T02:00:00Z", // 22:00 EDT
		end: "2027-07-02T11:00:00Z", // 07:00 EDT
		timezone: "America/New_York",
	}

	test("fall back keeps 22:00 start (inactive at 21:30 EST)", () => {
		// Buggy UTC-only logic would shift the start to 21:00 EST and report active
		expect(getQuietHoursWindowState(summerSaved, new Date("2027-11-10T21:30:00-05:00"))).toBe("inactive")
	})

	test("fall back keeps 22:00 start (active at 22:30 EST)", () => {
		expect(getQuietHoursWindowState(summerSaved, new Date("2027-11-10T22:30:00-05:00"))).toBe("active")
	})

	test("fall back keeps 07:00 end (active at 06:30 EST)", () => {
		expect(getQuietHoursWindowState(summerSaved, new Date("2027-11-11T06:30:00-05:00"))).toBe("active")
	})

	test("fall back keeps 07:00 end (inactive at 07:30 EST)", () => {
		// Buggy UTC-only logic would shift the end to 06:00 EST and report inactive
		expect(getQuietHoursWindowState(summerSaved, new Date("2027-11-11T07:30:00-05:00"))).toBe("inactive")
	})

	// Saved 22:00-07:00 in Paris during winter (CET, UTC+1)
	const parisWinter = {
		type: "daily" as const,
		start: "2027-01-02T21:00:00Z", // 22:00 CET
		end: "2027-01-03T06:00:00Z", // 07:00 CET
		timezone: "Europe/Paris",
	}

	test("Paris: spring forward keeps 22:00 start (active at 22:30 CEST)", () => {
		expect(getQuietHoursWindowState(parisWinter, new Date("2027-03-29T22:30:00+02:00"))).toBe("active")
	})

	test("Paris: spring forward keeps 07:00 end (inactive at 07:30 CEST)", () => {
		expect(getQuietHoursWindowState(parisWinter, new Date("2027-03-29T07:30:00+02:00"))).toBe("inactive")
	})

	// Paris falls back on 2027-10-31; saved during summer (CEST, UTC+2)
	const parisSummer = {
		type: "daily" as const,
		start: "2027-07-02T20:00:00Z", // 22:00 CEST
		end: "2027-07-03T05:00:00Z", // 07:00 CEST
		timezone: "Europe/Paris",
	}

	test("Paris: fall back keeps 22:00 start (inactive at 21:30 CET)", () => {
		expect(getQuietHoursWindowState(parisSummer, new Date("2027-11-10T21:30:00+01:00"))).toBe("inactive")
	})

	test("Paris: fall back keeps 07:00 end (active at 06:30 CET)", () => {
		expect(getQuietHoursWindowState(parisSummer, new Date("2027-11-11T06:30:00+01:00"))).toBe("active")
	})
})

describe("getQuietHoursWindowState (transition hours)", () => {
	test("spring-forward skipped interval 02:15-02:45 is not active at 03:00 EDT", () => {
		const skipped = {
			type: "daily" as const,
			start: "2027-01-15T07:15:00Z", // 02:15 EST
			end: "2027-01-15T07:45:00Z", // 02:45 EST
			timezone: "America/New_York",
		}
		expect(getQuietHoursWindowState(skipped, new Date("2027-03-14T06:59:00Z"))).toBe("inactive") // 01:59 EST
		expect(getQuietHoursWindowState(skipped, new Date("2027-03-14T07:00:00Z"))).toBe("inactive") // 03:00 EDT
	})

	test("spring-forward window 02:30-04:00 is active at 03:00 EDT", () => {
		const span = {
			type: "daily" as const,
			start: "2027-01-15T07:30:00Z", // 02:30 EST
			end: "2027-01-15T09:00:00Z", // 04:00 EST
			timezone: "America/New_York",
		}
		expect(getQuietHoursWindowState(span, new Date("2027-03-14T06:59:00Z"))).toBe("inactive") // 01:59 EST
		expect(getQuietHoursWindowState(span, new Date("2027-03-14T07:00:00Z"))).toBe("active") // 03:00 EDT
		expect(getQuietHoursWindowState(span, new Date("2027-03-14T08:00:00Z"))).toBe("inactive") // 04:00 EDT
	})

	test("fall-back window 01:15-01:45 is active during both occurrences of 01:30", () => {
		const repeated = {
			type: "daily" as const,
			start: "2027-07-15T05:15:00Z", // 01:15 EDT
			end: "2027-07-15T05:45:00Z", // 01:45 EDT
			timezone: "America/New_York",
		}
		expect(getQuietHoursWindowState(repeated, new Date("2027-11-07T05:30:00Z"))).toBe("active") // 01:30 EDT (first)
		expect(getQuietHoursWindowState(repeated, new Date("2027-11-07T06:30:00Z"))).toBe("active") // 01:30 EST (second)
		expect(getQuietHoursWindowState(repeated, new Date("2027-11-07T06:45:00Z"))).toBe("inactive") // 01:45 EST
	})
})

describe("getQuietHoursWindowState (daily, same-day, midnight-crossing, and equal endpoints)", () => {
	const sameDay = {
		type: "daily" as const,
		start: "2027-03-01T14:00:00Z", // 09:00 EST
		end: "2027-03-01T22:00:00Z", // 17:00 EST
		timezone: "America/New_York",
	}

	test("same-day window is active inside the window after spring forward", () => {
		expect(getQuietHoursWindowState(sameDay, new Date("2027-03-15T09:30:00-04:00"))).toBe("active")
	})

	test("same-day window is inactive after the end after spring forward", () => {
		expect(getQuietHoursWindowState(sameDay, new Date("2027-03-15T17:30:00-04:00"))).toBe("inactive")
	})

	test("same-day window is inactive before the start", () => {
		expect(getQuietHoursWindowState(sameDay, new Date("2027-03-15T08:59:00-04:00"))).toBe("inactive")
	})

	const crossing = {
		type: "daily" as const,
		start: "2027-03-01T03:00:00Z", // 22:00 EST
		end: "2027-03-01T07:00:00Z", // 02:00 EST
		timezone: "America/New_York",
	}

	test("midnight-crossing window is active late at night (23:00)", () => {
		expect(getQuietHoursWindowState(crossing, new Date("2027-03-20T23:00:00-04:00"))).toBe("active")
	})

	test("midnight-crossing window is active after midnight (01:00)", () => {
		expect(getQuietHoursWindowState(crossing, new Date("2027-03-20T01:00:00-04:00"))).toBe("active")
	})

	test("midnight-crossing window is inactive at the exact end (02:00)", () => {
		expect(getQuietHoursWindowState(crossing, new Date("2027-03-20T02:00:00-04:00"))).toBe("inactive")
	})

	test("midnight-crossing window is inactive during the day (12:00)", () => {
		expect(getQuietHoursWindowState(crossing, new Date("2027-03-20T12:00:00-04:00"))).toBe("inactive")
	})

	test("equal start and end is always inactive", () => {
		const empty = {
			type: "daily" as const,
			start: "2027-03-01T17:00:00Z", // 12:00 EST
			end: "2027-03-01T17:00:00Z", // 12:00 EST
			timezone: "America/New_York",
		}
		expect(getQuietHoursWindowState(empty, new Date("2027-03-20T12:00:00-04:00"))).toBe("inactive")
		expect(getQuietHoursWindowState(empty, new Date("2027-03-20T11:59:00-04:00"))).toBe("inactive")
		expect(getQuietHoursWindowState(empty, new Date("2027-03-20T12:01:00-04:00"))).toBe("inactive")
	})
})

describe("getQuietHoursWindowState (daily, midnight edge cases)", () => {
	// 00:00-00:30 saved in New York during winter (EST, UTC-5)
	const midnight = {
		type: "daily" as const,
		start: "2027-01-02T05:00:00Z", // 00:00 EST
		end: "2027-01-02T05:30:00Z", // 00:30 EST
		timezone: "America/New_York",
	}

	test("00:00 start is formatted as hour 0, not 24", () => {
		expect(getDailyTimeParts(new Date("2027-01-02T05:00:00Z"), "America/New_York")).toEqual({ hour: 0, minute: 0 })
	})

	test("window starting at 00:00 is active at 00:00 and 00:15", () => {
		expect(getQuietHoursWindowState(midnight, new Date("2027-03-20T00:00:00-04:00"))).toBe("active")
		expect(getQuietHoursWindowState(midnight, new Date("2027-03-20T00:15:00-04:00"))).toBe("active")
	})

	test("window ending at 00:30 is inactive at 00:30", () => {
		expect(getQuietHoursWindowState(midnight, new Date("2027-03-20T00:30:00-04:00"))).toBe("inactive")
	})

	test("window ending at 00:30 is inactive at 23:59", () => {
		expect(getQuietHoursWindowState(midnight, new Date("2027-03-19T23:59:00-04:00"))).toBe("inactive")
	})

	// 23:00-00:00 saved in New York during winter; end at exactly midnight
	const untilMidnight = {
		type: "daily" as const,
		start: "2027-01-02T04:00:00Z", // 23:00 EST
		end: "2027-01-02T05:00:00Z", // 00:00 EST
		timezone: "America/New_York",
	}

	test("window ending at 00:00 is active at 23:30 and treated as midnight-crossing", () => {
		expect(getQuietHoursWindowState(untilMidnight, new Date("2027-03-20T23:30:00-04:00"))).toBe("active")
	})
})

describe("getQuietHoursWindowState (legacy and invalid timezone match hub UTC fallback)", () => {
	// Saved as 03:00Z-12:00Z (22:00-07:00 EST); without a timezone the hub evaluates in UTC
	const legacy = {
		type: "daily" as const,
		start: "2027-01-02T03:00:00Z",
		end: "2027-01-02T12:00:00Z",
	}

	test("legacy record without timezone evaluates in UTC across seasons", () => {
		// 2027-03-16T02:30Z is 22:30 EDT, but 02:30 UTC is outside 03:00Z-12:00Z
		expect(getQuietHoursWindowState(legacy, new Date("2027-03-16T02:30:00Z"))).toBe("inactive")
		expect(getQuietHoursWindowState(legacy, new Date("2027-03-16T03:30:00Z"))).toBe("active")
		expect(getQuietHoursWindowState(legacy, new Date("2027-07-15T11:59:00Z"))).toBe("active")
		expect(getQuietHoursWindowState(legacy, new Date("2027-07-15T12:00:00Z"))).toBe("inactive")
	})

	test("invalid timezone and Local fall back to UTC without throwing", () => {
		for (const timezone of ["Mars/Olympus", "Local"]) {
			const record = { ...legacy, timezone }
			expect(getQuietHoursWindowState(record, new Date("2027-03-16T02:30:00Z"))).toBe("inactive")
			expect(getQuietHoursWindowState(record, new Date("2027-03-16T03:30:00Z"))).toBe("active")
		}
	})
})

describe("getQuietHoursWindowState (one-time)", () => {
	const record = {
		type: "one-time" as const,
		start: "2027-03-15T10:00:00Z",
		end: "2027-03-15T12:00:00Z",
	}

	test("active while now is inside the window", () => {
		expect(getQuietHoursWindowState(record, new Date("2027-03-15T11:00:00Z"))).toBe("active")
	})

	test("active at the exact start", () => {
		expect(getQuietHoursWindowState(record, new Date("2027-03-15T10:00:00Z"))).toBe("active")
	})

	test("past once now reaches the end", () => {
		expect(getQuietHoursWindowState(record, new Date("2027-03-15T12:00:00Z"))).toBe("past")
		expect(getQuietHoursWindowState(record, new Date("2027-03-16T12:00:00Z"))).toBe("past")
	})

	test("inactive before the start", () => {
		expect(getQuietHoursWindowState(record, new Date("2027-03-15T09:59:00Z"))).toBe("inactive")
	})
})

describe("formatDailyTimeInput", () => {
	test("uses the record timezone across DST (New York winter and summer)", () => {
		expect(formatDailyTimeInput(new Date("2027-01-15T03:00:00Z"), "America/New_York")).toBe("22:00") // EST
		expect(formatDailyTimeInput(new Date("2027-07-15T02:00:00Z"), "America/New_York")).toBe("22:00") // EDT
		expect(formatDailyTimeInput(new Date("2027-07-15T12:00:00Z"), "America/New_York")).toBe("08:00") // EDT
	})

	test("uses the record timezone across DST (Paris winter and summer)", () => {
		expect(formatDailyTimeInput(new Date("2027-01-15T21:00:00Z"), "Europe/Paris")).toBe("22:00") // CET
		expect(formatDailyTimeInput(new Date("2027-07-15T20:00:00Z"), "Europe/Paris")).toBe("22:00") // CEST
	})

	test("uses UTC when the timezone is UTC, empty, Local, or invalid", () => {
		expect(formatDailyTimeInput(new Date("2027-07-15T03:30:00Z"), "UTC")).toBe("03:30")
		expect(formatDailyTimeInput(new Date("2027-07-15T03:30:00Z"))).toBe("03:30")
		expect(formatDailyTimeInput(new Date("2027-07-15T03:30:00Z"), "Local")).toBe("03:30")
		expect(formatDailyTimeInput(new Date("2027-07-15T03:30:00Z"), "Mars/Olympus")).toBe("03:30")
	})

	test("formats midnight without hour 24", () => {
		expect(formatDailyTimeInput(new Date("2027-01-15T05:00:00Z"), "America/New_York")).toBe("00:00")
		expect(formatDailyTimeInput(new Date("2027-01-15T05:30:00Z"), "America/New_York")).toBe("00:30")
	})

	test("pads hours and minutes", () => {
		expect(formatDailyTimeInput(new Date("2027-01-15T09:05:00Z"), "UTC")).toBe("09:05")
	})
})

describe("formatDailyQuietHours", () => {
	test("labels the timezone when it differs from the browser timezone", () => {
		const record = { start: "2027-01-02T03:00:00Z", end: "2027-01-02T12:00:00Z", timezone: "America/New_York" }
		const expected = getBrowserTimeZone() === "America/New_York" ? "22:00 - 7:00" : "22:00 - 7:00 (America/New_York)"
		expect(formatDailyQuietHours(record, "en-GB")).toBe(expected)
	})

	test("formats start and end in the record timezone (Paris, summer saved)", () => {
		const record = { start: "2027-07-02T20:00:00Z", end: "2027-07-03T05:00:00Z", timezone: "Europe/Paris" }
		const expected = getBrowserTimeZone() === "Europe/Paris" ? "22:00 - 7:00" : "22:00 - 7:00 (Europe/Paris)"
		expect(formatDailyQuietHours(record, "en-GB")).toBe(expected)
	})

	test("formats legacy, invalid, and Local records in UTC", () => {
		const base = { start: "2027-01-02T03:00:00Z", end: "2027-01-02T12:00:00Z" }
		const expected = getBrowserTimeZone() === "UTC" ? "3:00 - 12:00" : "3:00 - 12:00 (UTC)"
		expect(formatDailyQuietHours(base, "en-GB")).toBe(expected)
		expect(formatDailyQuietHours({ ...base, timezone: "Mars/Olympus" }, "en-GB")).toBe(expected)
		expect(formatDailyQuietHours({ ...base, timezone: "Local" }, "en-GB")).toBe(expected)
	})

	test("uses the default locale when none is given", () => {
		const record = { start: "2027-01-02T22:00:00Z", end: "2027-01-03T07:00:00Z", timezone: "UTC" }
		const formatted = formatDailyQuietHours(record)
		const options: Intl.DateTimeFormatOptions = { hour: "numeric", minute: "2-digit", timeZone: "UTC" }
		const base = `${new Date(record.start).toLocaleTimeString([], options)} - ${new Date(record.end).toLocaleTimeString([], options)}`
		const expected = getBrowserTimeZone() === "UTC" ? base : `${base} (UTC)`
		expect(formatted).toBe(expected)
	})
})

describe("dailyTimeToIso", () => {
	test("returns an ISO string whose hours and minutes match in the browser timezone", () => {
		for (const [input, h, m] of [
			["00:00", 0, 0],
			["09:05", 9, 5],
			["12:34", 12, 34],
			["22:00", 22, 0],
			["23:59", 23, 59],
		] as const) {
			const iso = dailyTimeToIso(input, new Date(2027, 0, 15, 12))
			expect(iso).toMatch(/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{3}Z$/)
			const date = new Date(iso)
			expect(date.getHours()).toBe(h)
			expect(date.getMinutes()).toBe(m)
			expect(date.getSeconds()).toBe(0)
		}
	})

	test("preserves target timezone across cross-timezone edits regardless of process TZ", () => {
		// Editing a 22:00 America/New_York window (winter) from any browser timezone keeps 03:00Z
		const winterIso = dailyTimeToIso("22:00", new Date("2027-01-15T12:00:00Z"), "America/New_York")
		expect(winterIso).toBe("2027-01-16T03:00:00.000Z")
		expect(formatDailyTimeInput(new Date(winterIso), "America/New_York")).toBe("22:00")

		// Editing a 22:00 America/New_York window (summer) keeps 02:00Z
		const summerIso = dailyTimeToIso("22:00", new Date("2027-07-15T12:00:00Z"), "America/New_York")
		expect(summerIso).toBe("2027-07-16T02:00:00.000Z")
		expect(formatDailyTimeInput(new Date(summerIso), "America/New_York")).toBe("22:00")

		// Editing in Europe/Paris keeps CET/CEST offsets
		expect(dailyTimeToIso("22:00", new Date("2027-01-15T12:00:00Z"), "Europe/Paris")).toBe("2027-01-15T21:00:00.000Z")
		expect(dailyTimeToIso("22:00", new Date("2027-07-15T12:00:00Z"), "Europe/Paris")).toBe("2027-07-15T20:00:00.000Z")
	})

	test("treats explicit empty timezone as UTC while omitted uses browser timezone", () => {
		expect(dailyTimeToIso("22:00", new Date("2027-01-15T12:00:00Z"), "")).toBe("2027-01-15T22:00:00.000Z")
		const omitted = dailyTimeToIso("22:00", new Date(2027, 0, 15, 12))
		expect(new Date(omitted).getHours()).toBe(22)
		expect(new Date(omitted).getMinutes()).toBe(0)
	})

	test("moves to the next day deterministically when a wall-clock hour is skipped by spring forward", () => {
		// 02:30 does not exist on 2027-03-14 in America/New_York; 2027-03-15 02:30 EDT is 06:30Z
		const iso = dailyTimeToIso("02:30", new Date("2027-03-14T16:00:00Z"), "America/New_York")
		expect(iso).toBe("2027-03-15T06:30:00.000Z")
		expect(getDailyTimeParts(new Date(iso), "America/New_York")).toEqual({ hour: 2, minute: 30 })
	})
})

describe("getBrowserTimeZone", () => {
	test("returns a non-empty IANA zone", () => {
		const tz = getBrowserTimeZone()
		expect(tz.length).toBeGreaterThan(0)
		// a valid zone can be used with Intl without throwing
		expect(() => new Intl.DateTimeFormat("en-GB", { timeZone: tz }).format(new Date())).not.toThrow()
	})
})
