package cmd

import (
	"fmt"
	"strings"
	"time"

	"github.com/XANi/timelord/db"
	"github.com/XANi/timelord/normalize"
)

// taskArgs splits the arguments of a command that takes a task: arguments
// starting with "+" are tags, the rest form the name (doc/cli.md#task-name-and-tags).
// Tag typos are corrected; corrections lists a message for each.
func taskArgs(args, tagFlags []string) (name string, tags []string, corrections []string) {
	var words []string
	raw := append([]string{}, tagFlags...)
	for _, a := range args {
		if tag, ok := strings.CutPrefix(a, "+"); ok {
			raw = append(raw, tag)
			continue
		}
		words = append(words, a)
	}
	for _, tag := range raw {
		if fixed, changed := normalize.FixTagTypos(tag); changed {
			corrections = append(corrections, fmt.Sprintf("corrected tag %q to %q", tag, fixed))
			tag = fixed
		}
		tags = append(tags, tag)
	}
	return strings.Join(words, " "), tags, corrections
}

// taskLabel is how messages name a task: "name" [tag, tag].
func taskLabel(t *db.TaskInfo) string {
	if len(t.Tags) == 0 {
		return fmt.Sprintf("%q", t.Name)
	}
	return fmt.Sprintf("%q [%s]", t.Name, strings.Join(t.TagNames(), ", "))
}

// durationUnits are the units of formatDuration, largest first: Go's
// h, m and s plus days of 24h and weeks of 7 days.
var durationUnits = []struct {
	size time.Duration
	name string
}{
	{7 * 24 * time.Hour, "w"},
	{24 * time.Hour, "d"},
	{time.Hour, "h"},
	{time.Minute, "m"},
	{time.Second, "s"},
}

// formatDuration shows a duration like Go's time.Duration.String, cut to
// whole seconds, with weeks and days above hours: "45s", "1h5m0s",
// "1w2d3h0m0s".
func formatDuration(d time.Duration) string {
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
	for _, u := range durationUnits {
		n := d / u.size
		d -= n * u.size
		if n > 0 || started {
			fmt.Fprintf(&b, "%d%s", n, u.name)
			started = true
		}
	}
	return b.String()
}

// formatClock shows a time in now's time zone: "15:04" on now's date,
// "2006-01-02 15:04" on any other.
func formatClock(t, now time.Time) string {
	t = t.In(now.Location())
	if db.DateOf(t) == db.DateOf(now) {
		return t.Format("15:04")
	}
	return t.Format("2006-01-02 15:04")
}

// entryDuration is how long a time entry ran, up to now while running.
func entryDuration(e *db.TimeEntry, now time.Time) time.Duration {
	if e.End != nil {
		return e.End.Sub(e.Start)
	}
	return now.Sub(e.Start)
}
