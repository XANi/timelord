package cmd

import (
	"errors"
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

// formatClock shows a time in now's time zone: "15:04" on now's date,
// "2006-01-02 15:04" on any other.
func formatClock(t, now time.Time) string {
	t = t.In(now.Location())
	if isToday(t, now) {
		return t.Format("15:04")
	}
	return t.Format("2006-01-02 15:04")
}

// isToday reports whether t is on now's calendar date, in now's time zone.
// Like task dates, it switches at midnight; day_end is not used.
func isToday(t, now time.Time) bool {
	return db.DateOf(t.In(now.Location())) == db.DateOf(now)
}

// entryDuration is how long a time entry ran, up to now while running.
func entryDuration(e *db.TimeEntry, now time.Time) time.Duration {
	if e.End != nil {
		return e.End.Sub(e.Start)
	}
	return now.Sub(e.Start)
}

// entryAlias returns a time entry's alias, "@3-2", numbering it if it
// has none (doc/cli.md#aliases).
func entryAlias(d *db.DB, e *db.TimeEntry, now time.Time) (string, error) {
	m, err := d.EntryAliases([]db.TimeEntry{*e}, now)
	if err != nil {
		return "", err
	}
	return m[e.ID].String(), nil
}

// resolveAlias looks up an alias typed by the user.
func resolveAlias(d *db.DB, al db.Alias, now time.Time) (*db.TaskInfo, *db.TimeEntry, error) {
	task, entry, err := d.ResolveAlias(al, now)
	if errors.Is(err, db.ErrUnknownAlias) {
		return nil, nil, fmt.Errorf("%w; list shows the aliases of time entries and their tasks", err)
	}
	return task, entry, err
}
