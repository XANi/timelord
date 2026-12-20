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
