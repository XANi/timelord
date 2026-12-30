package db

import (
	"database/sql/driver"
	"fmt"
	"time"
)

// Status of a task (doc/data-model.md#status).
type Status string

const (
	// StatusNew is derived, never stored: an open task without time entries.
	StatusNew       Status = "new"
	StatusOpen      Status = "open"
	StatusStalled   Status = "stalled"
	StatusScheduled Status = "scheduled"
	StatusWaiting   Status = "waiting"
	StatusDone      Status = "done"
)

// ParseStatus parses a status that can be stored, so not StatusNew.
func ParseStatus(s string) (Status, error) {
	switch st := Status(s); st {
	case StatusOpen, StatusStalled, StatusScheduled, StatusWaiting, StatusDone:
		return st, nil
	case StatusNew:
		return "", fmt.Errorf("status %q cannot be set, it means a task has no time entries yet", s)
	default:
		return "", fmt.Errorf("unknown status %q", s)
	}
}

const dateLayout = "2006-01-02"

// Date is a calendar date without time of day or time zone
// (doc/data-model.md#dates). Stored as "2006-01-02".
type Date struct {
	Year  int
	Month time.Month
	Day   int
}

func ParseDate(s string) (Date, error) {
	t, err := time.Parse(dateLayout, s)
	if err != nil {
		return Date{}, fmt.Errorf("invalid date %q, expected YYYY-MM-DD", s)
	}
	return DateOf(t), nil
}

// DateOf returns the calendar date of t in t's location.
func DateOf(t time.Time) Date {
	y, m, d := t.Date()
	return Date{Year: y, Month: m, Day: d}
}

// AddDays returns the date n days later (earlier for negative n).
func (d Date) AddDays(n int) Date {
	return DateOf(time.Date(d.Year, d.Month, d.Day+n, 12, 0, 0, 0, time.UTC))
}

func (d Date) String() string {
	return fmt.Sprintf("%04d-%02d-%02d", d.Year, d.Month, d.Day)
}

// Before reports whether d is earlier than o.
func (d Date) Before(o Date) bool {
	if d.Year != o.Year {
		return d.Year < o.Year
	}
	if d.Month != o.Month {
		return d.Month < o.Month
	}
	return d.Day < o.Day
}

// maxDate is later than any real date: the end of a range that is still open.
var maxDate = Date{Year: 9999, Month: time.December, Day: 31}

// DayRange is a range of days, both ends included.
type DayRange struct{ First, Last Date }

// Overlaps reports whether the two ranges have a day in common.
func (r DayRange) Overlaps(o DayRange) bool {
	return !r.Last.Before(o.First) && !o.Last.Before(r.First)
}

// extend widens r to include o.
func (r DayRange) extend(o DayRange) DayRange {
	if o.First.Before(r.First) {
		r.First = o.First
	}
	if r.Last.Before(o.Last) {
		r.Last = o.Last
	}
	return r
}

func (r DayRange) String() string {
	if r.First == r.Last {
		return r.First.String()
	}
	return r.First.String() + " to " + r.Last.String()
}

// Days maps moments to days (doc/reports.md#days): in Location, a day
// begins at End and is named after the date it begins on. With End 06:00,
// the day 2026-12-20 runs from 2026-12-20 06:00 to 2026-12-21 06:00. The
// zero End is midnight; a nil Location means time.Local.
type Days struct {
	Location *time.Location
	End      TimeOfDay
}

// Of returns the day t falls on.
func (d Days) Of(t time.Time) Date {
	loc := d.Location
	if loc == nil {
		loc = time.Local
	}
	t = t.In(loc)
	y, m, day := t.Date()
	if t.Hour() < d.End.Hour || (t.Hour() == d.End.Hour && t.Minute() < d.End.Minute) {
		day--
	}
	return DateOf(time.Date(y, m, day, 12, 0, 0, 0, time.UTC))
}

// Start returns the moment the day begins.
func (d Days) Start(day Date) time.Time {
	loc := d.Location
	if loc == nil {
		loc = time.Local
	}
	return time.Date(day.Year, day.Month, day.Day, d.End.Hour, d.End.Minute, 0, 0, loc)
}

// Range returns the days the period from start to end has time on. An end
// exactly at the end of a day does not reach the next one; a period that
// ends before it starts is taken the other way round.
func (d Days) Range(start, end time.Time) DayRange {
	if end.Before(start) {
		start, end = end, start
	}
	r := DayRange{First: d.Of(start), Last: d.Of(start)}
	if end.After(start) {
		r.Last = d.Of(end.Add(-time.Nanosecond))
	}
	return r
}

// Reached reports whether the date has been reached at now: from 00:00 on
// that date in now's location. The configurable day end is not used.
func (d Date) Reached(now time.Time) bool {
	return !DateOf(now).Before(d)
}

func (d Date) Value() (driver.Value, error) { return d.String(), nil }

func (d *Date) Scan(src any) error {
	s, err := scanString(src)
	if err != nil {
		return err
	}
	p, err := ParseDate(s)
	if err != nil {
		return err
	}
	*d = p
	return nil
}

func (Date) GormDataType() string { return "string" }

func (d Date) MarshalText() ([]byte, error) { return []byte(d.String()), nil }

func (d *Date) UnmarshalText(b []byte) error {
	p, err := ParseDate(string(b))
	if err != nil {
		return err
	}
	*d = p
	return nil
}

const timeOfDayLayout = "15:04"

// TimeOfDay is a local wall-clock time without date or time zone, used for
// the optional scheduled time. Stored as "15:04".
type TimeOfDay struct {
	Hour   int
	Minute int
}

func ParseTimeOfDay(s string) (TimeOfDay, error) {
	t, err := time.Parse(timeOfDayLayout, s)
	if err != nil {
		return TimeOfDay{}, fmt.Errorf("invalid time of day %q, expected HH:MM", s)
	}
	return TimeOfDay{Hour: t.Hour(), Minute: t.Minute()}, nil
}

func (t TimeOfDay) String() string { return fmt.Sprintf("%02d:%02d", t.Hour, t.Minute) }

func (t TimeOfDay) Value() (driver.Value, error) { return t.String(), nil }

func (t *TimeOfDay) Scan(src any) error {
	s, err := scanString(src)
	if err != nil {
		return err
	}
	p, err := ParseTimeOfDay(s)
	if err != nil {
		return err
	}
	*t = p
	return nil
}

func (TimeOfDay) GormDataType() string { return "string" }

func (t TimeOfDay) MarshalText() ([]byte, error) { return []byte(t.String()), nil }

func (t *TimeOfDay) UnmarshalText(b []byte) error {
	p, err := ParseTimeOfDay(string(b))
	if err != nil {
		return err
	}
	*t = p
	return nil
}

func scanString(src any) (string, error) {
	switch v := src.(type) {
	case string:
		return v, nil
	case []byte:
		return string(v), nil
	default:
		return "", fmt.Errorf("cannot scan %T into a date or time", src)
	}
}

// dbTime prepares a timestamp for storage: UTC, whole seconds. A single
// format keeps string comparisons in SQLite in chronological order.
func dbTime(t time.Time) time.Time {
	return t.UTC().Truncate(time.Second)
}
