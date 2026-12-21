// Package timespec parses and formats times and durations the way users
// write them on the command line and in the web UI
// (doc/cli.md#times-and-durations).
package timespec

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

const (
	Day  = 24 * time.Hour
	Week = 7 * Day
)

// units of FormatDuration and ParseDuration, largest first: Go's h, m and
// s plus days of 24 hours and weeks of 7 days.
var units = []struct {
	size time.Duration
	name string
}{
	{Week, "w"},
	{Day, "d"},
	{time.Hour, "h"},
	{time.Minute, "m"},
	{time.Second, "s"},
}

// FormatDuration shows a duration like Go's time.Duration.String, cut to
// whole seconds, with weeks and days above hours: "45s", "1h5m0s",
// "1w2d3h0m0s".
func FormatDuration(d time.Duration) string {
	d = d.Truncate(time.Second)
	if d == 0 {
		return "0s"
	}
	var b strings.Builder
	if d < 0 {
		b.WriteByte('-')
		d = -d
	}
	started := false
	for _, u := range units {
		n := d / u.size
		d -= n * u.size
		if n > 0 || started {
			fmt.Fprintf(&b, "%d%s", n, u.name)
			started = true
		}
	}
	return b.String()
}

var durationPart = regexp.MustCompile(`^([0-9]+(?:\.[0-9]*)?|\.[0-9]+)([wdhms])`)

// ParseDuration reads what FormatDuration writes and Go's duration format,
// without units below seconds: "90m", "1h30m", "1.5h", "2d", "1w2d3h0m0s".
// Spaces between the parts are allowed: "1h 30m". A leading "-" makes it
// negative; "0" is zero.
func ParseDuration(s string) (time.Duration, error) {
	in := strings.ReplaceAll(strings.TrimSpace(s), " ", "")
	neg := false
	if rest, ok := strings.CutPrefix(in, "-"); ok {
		neg, in = true, rest
	} else {
		in = strings.TrimPrefix(in, "+")
	}
	if in == "0" {
		return 0, nil
	}
	if in == "" {
		return 0, fmt.Errorf("invalid duration %q", s)
	}
	var total time.Duration
	for in != "" {
		m := durationPart.FindStringSubmatch(in)
		if m == nil {
			return 0, fmt.Errorf("invalid duration %q: use units w, d, h, m and s, as in 1h30m or 2d", s)
		}
		in = in[len(m[0]):]
		var part time.Duration
		var err error
		switch m[2] {
		case "w", "d":
			// in hours, so Go parses the number, decimals included
			part, err = time.ParseDuration(m[1] + "h")
			if m[2] == "w" {
				part *= 7 * 24
			} else {
				part *= 24
			}
		default:
			part, err = time.ParseDuration(m[0])
		}
		if err != nil {
			return 0, fmt.Errorf("invalid duration %q: %w", s, err)
		}
		total += part
	}
	if neg {
		total = -total
	}
	return total, nil
}

var (
	dateTimeLayouts = []string{
		"2006-01-02 15:04",
		"2006-01-02 15:04:05",
		"2006-01-02T15:04",
		"2006-01-02T15:04:05",
	}
	timeOfDayLayouts = []string{"15:04", "15:04:05"}
)

// ParseTime reads an absolute or relative time, in now's time zone:
//
//	now
//	4h ago, 1h30m ago, 2d ago   a duration as in ParseDuration, before now
//	15:04, 15:04:05             today
//	today 15:04, yesterday 15:04
//	2006-01-02 15:04[:05]       also with T instead of the space
//	2006-01-02T15:04:05+01:00   RFC 3339, in its own time zone
//
// The result is not checked against now: "23:00" is today at 23:00 even
// when that is still to come.
func ParseTime(s string, now time.Time) (time.Time, error) {
	in := strings.Join(strings.Fields(s), " ")
	lower := strings.ToLower(in)
	if lower == "now" {
		return now, nil
	}
	if ago, ok := strings.CutSuffix(lower, "ago"); ok {
		d, err := ParseDuration(ago)
		if err != nil {
			return time.Time{}, fmt.Errorf("invalid time %q: %w", s, err)
		}
		if d < 0 {
			return time.Time{}, fmt.Errorf("invalid time %q: negative duration", s)
		}
		return now.Add(-d), nil
	}
	day := now
	clock := in
	if rest, ok := strings.CutPrefix(lower, "today "); ok {
		clock = rest
	} else if rest, ok := strings.CutPrefix(lower, "yesterday "); ok {
		day, clock = now.AddDate(0, 0, -1), rest
	}
	for _, layout := range timeOfDayLayouts {
		if t, err := time.Parse(layout, clock); err == nil {
			y, m, d := day.Date()
			return time.Date(y, m, d, t.Hour(), t.Minute(), t.Second(), 0, now.Location()), nil
		}
	}
	if clock == in {
		for _, layout := range dateTimeLayouts {
			if t, err := time.ParseInLocation(layout, in, now.Location()); err == nil {
				return t, nil
			}
		}
		if t, err := time.Parse(time.RFC3339, in); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf(`invalid time %q: use "now", "4h ago", "15:04", "yesterday 15:04" or "2006-01-02 15:04"`, s)
}

// IsTimeOfDay reports whether s is a bare time of day such as "15:04",
// which ParseTime places on today's date.
func IsTimeOfDay(s string) bool {
	for _, layout := range timeOfDayLayouts {
		if _, err := time.Parse(layout, strings.TrimSpace(s)); err == nil {
			return true
		}
	}
	return false
}
