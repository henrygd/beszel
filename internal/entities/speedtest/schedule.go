package speedtest

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"ganigeorgiev.com/pocketbase/pocketbase/tools/cron"
)

// MinScheduleGap is the shortest allowed time between scheduled runs, in minutes.
const MinScheduleGap = 15

// scheduleCheckDays covers four years plus a week, so schedules on February 29
// and weekday-and-date combinations show up at least once.
const scheduleCheckDays = 4*366 + 7

// NormalizeSchedule collapses runs of whitespace, which the cron parser
// doesn't accept, into single spaces.
func NormalizeSchedule(expr string) string {
	return strings.Join(strings.Fields(expr), " ")
}

// ParseSchedule parses a cron expression after normalizing its whitespace.
// Expressions use PocketBase's cron syntax: five fields or a macro such as @hourly.
// Unlike standard cron, a run must match both the day of month and the day of week.
func ParseSchedule(expr string) (*cron.Schedule, error) {
	return cron.NewSchedule(NormalizeSchedule(expr))
}

// ValidateSchedule reports whether the expression is valid, runs at least once,
// and never runs twice within MinScheduleGap minutes.
func ValidateSchedule(expr string) error {
	schedule, err := ParseSchedule(expr)
	if err != nil {
		return err
	}
	minGap, ok := scheduleMinGap(schedule)
	if !ok {
		return errors.New("schedule never runs")
	}
	if minGap < MinScheduleGap {
		return fmt.Errorf("runs must be at least %d minutes apart", MinScheduleGap)
	}
	return nil
}

// scheduleMinGap returns the shortest time in minutes between two runs of the
// schedule. ok is false if the schedule never runs. A schedule that runs once
// in the checked period has no gap and returns MinScheduleGap.
func scheduleMinGap(schedule *cron.Schedule) (minGap int, ok bool) {
	var times []int
	for hour := range schedule.Hours {
		for minute := range schedule.Minutes {
			times = append(times, hour*60+minute)
		}
	}
	slices.Sort(times)

	// Walk calendar days in UTC, which has no DST, so each day is 1440 minutes.
	start := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	prev, runs := 0, 0
	minGap = MinScheduleGap
	for i := range scheduleCheckDays {
		day := start.AddDate(0, 0, i)
		if !scheduleMatchesDay(schedule, day) {
			continue
		}
		for _, t := range times {
			at := i*1440 + t
			if runs > 0 && (runs == 1 || at-prev < minGap) {
				minGap = at - prev
			}
			prev = at
			runs++
			if minGap < MinScheduleGap {
				// Too frequent already; no need to check the rest.
				return minGap, true
			}
		}
	}
	return minGap, runs > 0
}

// scheduleMatchesDay reports whether the schedule runs on the given day.
func scheduleMatchesDay(schedule *cron.Schedule, day time.Time) bool {
	_, dayOK := schedule.Days[day.Day()]
	_, monthOK := schedule.Months[int(day.Month())]
	_, weekdayOK := schedule.DaysOfWeek[int(day.Weekday())]
	return dayOK && monthOK && weekdayOK
}
