// Package report computes report figures from time entries
// (doc/reports.md).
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
	type span struct{ start, end time.Time }
	spans := make([]span, 0, len(entries))
	for _, e := range entries {
		if e.Deleted {
			continue
		}
		end := now
		if e.End != nil {
			end = *e.End
		}
		if end.After(e.Start) {
			spans = append(spans, span{e.Start, end})
		}
	}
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
