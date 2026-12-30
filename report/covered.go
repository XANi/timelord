// Package report builds reports from tasks and time entries
// (doc/reports.md): the figures and the grouping, independent of the output
// format. Output formats live in subpackages, such as report/xlsx.
package report

import (
	"slices"
	"time"

	"github.com/XANi/timelord/db"
)

// Covered returns the time covered by the time entries: overlapping time
// counts once (doc/reports.md#totals-and-overlapping-time-entries). Running
// time entries count up to now. Deleted time entries and time entries that
// end before they start count as nothing.
func Covered(entries []db.TimeEntry, now time.Time) time.Duration {
	spans := make([]span, 0, len(entries))
	for _, e := range entries {
		if e.Deleted {
			continue
		}
		end := now
		if e.End != nil {
			end = *e.End
		}
		spans = append(spans, span{e.Start, end})
	}
	return covered(spans)
}

// span is a period of time, [start, end).
type span struct{ start, end time.Time }

// covered returns the time covered by the spans, overlaps counted once.
// Spans that end before they start count as nothing.
func covered(spans []span) time.Duration {
	spans = slices.DeleteFunc(slices.Clone(spans), func(s span) bool { return !s.end.After(s.start) })
	if len(spans) == 0 {
		return 0
	}
	slices.SortFunc(spans, func(a, b span) int { return a.start.Compare(b.start) })
	var total time.Duration
	cur := spans[0]
	for _, s := range spans[1:] {
		if s.start.After(cur.end) {
			total += cur.end.Sub(cur.start)
			cur = s
			continue
		}
		if s.end.After(cur.end) {
			cur.end = s.end
		}
	}
	return total + cur.end.Sub(cur.start)
}
