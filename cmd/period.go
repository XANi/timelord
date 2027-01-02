package cmd

import (
	"fmt"
	"strings"
	"time"

	"github.com/XANi/timelord/db"
)

// periods are the names of common time ranges (doc/cli.md#list).
var periods = []string{":today", ":yesterday", ":week", ":last-week", ":month", ":last-month"}

// periodBounds returns [from, to) of a named period: whole days, ending at
// the day end, with weeks starting on weekStart.
func periodBounds(period string, now time.Time, days db.Days, weekStart time.Weekday) (from, to time.Time, err error) {
	today := days.Of(now)
	var first, next db.Date
	switch strings.ToLower(period) {
	case ":today":
		first, next = today, today.AddDays(1)
	case ":yesterday":
		first, next = today.AddDays(-1), today
	case ":week", ":last-week":
		first = startOfWeek(today, weekStart)
		if strings.EqualFold(period, ":last-week") {
			first = first.AddDays(-7)
		}
		next = first.AddDays(7)
	case ":month":
		first = db.Date{Year: today.Year, Month: today.Month, Day: 1}
		next = addMonths(first, 1)
	case ":last-month":
		next = db.Date{Year: today.Year, Month: today.Month, Day: 1}
		first = addMonths(next, -1)
	default:
		return from, to, fmt.Errorf("unknown period %q; use one of %s", period, strings.Join(periods, ", "))
	}
	return days.Start(first), days.Start(next), nil
}

// startOfWeek returns the last date on or before day that falls on
// weekStart.
func startOfWeek(day db.Date, weekStart time.Weekday) db.Date {
	wd := time.Date(day.Year, day.Month, day.Day, 12, 0, 0, 0, time.UTC).Weekday()
	return day.AddDays(-((int(wd) - int(weekStart) + 7) % 7))
}

// addMonths moves the first day of a month by n months.
func addMonths(first db.Date, n int) db.Date {
	return db.DateOf(time.Date(first.Year, first.Month+time.Month(n), 1, 12, 0, 0, 0, time.UTC))
}

// describeBounds shows [from, to) as days when both are day starts, as
// times otherwise.
func describeBounds(from, to, now time.Time, days db.Days) string {
	if days.Start(days.Of(from)).Equal(from) && days.Start(days.Of(to)).Equal(to) {
		return db.DayRange{First: days.Of(from), Last: days.Of(to).AddDays(-1)}.String()
	}
	return formatClock(from, now) + " to " + formatClock(to, now)
}
