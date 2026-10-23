import { plural, t } from "@lingui/core/macro"
import { describeSpeedtestSchedule, type ScheduleDays } from "@/lib/speedtest-utils"
import { hourWithMinutes } from "@/lib/utils"

/** Formats an hour and minute as a local time, following the user's hour format. */
function formatTime(hour: number, minute: number) {
	return hourWithMinutes(new Date(2000, 0, 2, hour, minute).toISOString())
}

function formatList(items: string[]) {
	return new Intl.ListFormat(undefined, { style: "long", type: "conjunction" }).format(items)
}

/** Formats days of the week (0 is Sunday) as names, e.g. "Monday and Wednesday". */
function formatWeekdays(days: number[]) {
	const formatter = new Intl.DateTimeFormat(undefined, { weekday: "long" })
	// 2000-01-02 was a Sunday.
	return formatList(days.map((day) => formatter.format(new Date(2000, 0, 2 + day))))
}

function withDays(text: string, days: ScheduleDays) {
	if (days === "all") return text
	if (days === "weekdays") return t`${text} on weekdays`
	if (days === "weekends") return t`${text} on weekends`
	const weekdays = formatWeekdays(days)
	return t`${text} on ${weekdays}`
}

/**
 * Formats a speedtest schedule as plain text, e.g. "Every 6 hours at :05" or
 * "At 3:30 AM on weekdays". Schedules too complex to describe are returned as is.
 */
export function formatSpeedtestSchedule(expr: string) {
	const description = describeSpeedtestSchedule(expr)
	if (!description) return expr
	let text: string
	switch (description.kind) {
		case "minutes": {
			const { step, start } = description
			const offset = `:${String(start).padStart(2, "0")}`
			text =
				start === 0
					? plural(step, { one: "Every minute", other: "Every # minutes" })
					: plural(step, { one: "Every minute", other: `Every # minutes from ${offset}` })
			break
		}
		case "hours": {
			const { step, start, minute } = description
			const offset = `:${String(minute).padStart(2, "0")}`
			if (start === 0) {
				text = plural(step, { one: `Every hour at ${offset}`, other: `Every # hours at ${offset}` })
			} else {
				const time = formatTime(start, minute)
				text = plural(step, { one: `Every hour from ${time}`, other: `Every # hours from ${time}` })
			}
			break
		}
		case "times": {
			const times = formatList(description.times.map(([hour, minute]) => formatTime(hour, minute)))
			text = t`At ${times}`
			break
		}
	}
	return withDays(text, description.days)
}
