package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/XANi/timelord/db"
	"github.com/XANi/timelord/report"
	"github.com/XANi/timelord/timespec"
	"github.com/urfave/cli/v3"
)

func init() {
	register(listCommand)
}

func listCommand(app *App) *cli.Command {
	return &cli.Command{
		Name:      "list",
		Usage:     "list time entries in chronological order, with their aliases",
		ArgsUsage: "[" + strings.Join(periods, " | ") + "]",
		Description: "Lists this week's time entries by default, day by day. A period or\n" +
			"--from and --to choose others; --from and --to take a day (2026-12-01,\n" +
			"today, yesterday), counted whole, or a time as in start --from. Days end\n" +
			"at day_end and weeks start on week_start (monday) from the config file.\n\n" +
			"Each time entry starts with its alias, @3-2, and @3 is its task's:\n" +
			"  timelord start @3      start a time entry on task @3\n" +
			"  timelord delete @3-2   delete time entry @3-2\n" +
			"Aliases are numbered on this machine only, and a number goes to\n" +
			"another task once it has not been shown for a week.",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "from", Usage: "first `DAY` (or time) to list"},
			&cli.StringFlag{Name: "to", Usage: "last `DAY` to list, included (or the time to list until)"},
		},
		Action: func(ctx context.Context, c *cli.Command) error {
			now := app.Now().Truncate(time.Second)
			days, err := app.days(now)
			if err != nil {
				return err
			}
			weekStart, err := app.weekStart()
			if err != nil {
				return err
			}
			from, to, err := listBounds(c, now, days, weekStart)
			if err != nil {
				return err
			}
			d, err := app.openDB(false)
			if err != nil {
				return err
			}
			defer d.Close()
			return printList(out(c), d, from, to, now, days)
		},
	}
}

// listBounds returns [from, to) from the period argument, or --from and
// --to; this week by default.
func listBounds(c *cli.Command, now time.Time, days db.Days, weekStart time.Weekday) (from, to time.Time, err error) {
	period := ":week"
	switch args := c.Args().Slice(); {
	case len(args) > 1:
		return from, to, fmt.Errorf("list takes one period, got %q", strings.Join(args, " "))
	case len(args) == 1 && (c.IsSet("from") || c.IsSet("to")):
		return from, to, fmt.Errorf("%s cannot be used with --from or --to", args[0])
	case len(args) == 1:
		period = args[0]
	}
	if from, to, err = periodBounds(period, now, days, weekStart); err != nil {
		return from, to, err
	}
	if s := c.String("from"); s != "" {
		if from, err = reportBound(s, now, days, false); err != nil {
			return from, to, fmt.Errorf("--from: %w", err)
		}
	}
	if s := c.String("to"); s != "" {
		if to, err = reportBound(s, now, days, true); err != nil {
			return from, to, fmt.Errorf("--to: %w", err)
		}
	}
	if !to.After(from) {
		return from, to, errors.New("--to must be later than --from")
	}
	return from, to, nil
}

// listRow is one printed time entry.
type listRow struct {
	alias, times, duration, task string
}

// printList prints the time entries overlapping [from, to), under the day
// each started on, with their aliases in front. Time entries of deleted
// tasks are left out.
func printList(w io.Writer, d *db.DB, from, to, now time.Time, days db.Days) error {
	all, err := d.ListTimeEntries(db.TimeEntryFilter{From: from, To: to})
	if err != nil {
		return err
	}
	tasks := map[string]*db.TaskInfo{}
	var entries []db.TimeEntry
	for _, e := range all {
		if e.End == nil && !now.After(from) {
			continue // running, so it ends now: before the period
		}
		task, ok := tasks[e.TaskID]
		if !ok {
			if task, err = d.GetTask(e.TaskID); err != nil {
				return err
			}
			tasks[e.TaskID] = task
		}
		if !task.Deleted {
			entries = append(entries, e)
		}
	}
	if len(entries) == 0 {
		fmt.Fprintf(w, "no time entries from %s\n", describeBounds(from, to, now, days))
		return nil
	}
	aliases, err := d.EntryAliases(entries, now)
	if err != nil {
		return err
	}

	// entries come ordered by start, so each day's are together
	type day struct {
		date    db.Date
		entries []db.TimeEntry
		rows    []listRow
	}
	var list []*day
	for _, e := range entries {
		date := days.Of(e.Start)
		if len(list) == 0 || list[len(list)-1].date != date {
			list = append(list, &day{date: date})
		}
		cur := list[len(list)-1]
		cur.entries = append(cur.entries, e)
		cur.rows = append(cur.rows, listRow{
			alias:    aliases[e.ID].String(),
			times:    listTimes(&e, date, now, days),
			duration: timespec.FormatDuration(entryDuration(&e, now)),
			task:     listTask(tasks[e.TaskID], &e),
		})
	}
	var width listRow
	for _, day := range list {
		for _, r := range day.rows {
			width.alias = longer(width.alias, r.alias)
			width.times = longer(width.times, r.times)
			width.duration = longer(width.duration, r.duration)
		}
	}
	for i, day := range list {
		if i > 0 {
			fmt.Fprintln(w)
		}
		weekday := time.Date(day.date.Year, day.date.Month, day.date.Day, 12, 0, 0, 0, time.UTC).Format("Mon")
		fmt.Fprintf(w, "%s %s  %s\n", day.date, weekday, timespec.FormatDuration(report.Covered(day.entries, now)))
		for _, r := range day.rows {
			fmt.Fprintf(w, "%-*s  %-*s  %-*s  %s\n",
				len(width.alias), r.alias, len(width.times), r.times, len(width.duration), r.duration, r.task)
		}
	}
	if len(list) > 1 {
		fmt.Fprintf(w, "\ntotal %s\n", timespec.FormatDuration(report.Covered(entries, now)))
	}
	return nil
}

func longer(a, b string) string {
	if len(b) > len(a) {
		return b
	}
	return a
}

// listTimes shows a time entry's start and end on the day it is listed
// under: "09:00-10:30", an end on a later day with its date, "09:00-now"
// while running.
func listTimes(e *db.TimeEntry, day db.Date, now time.Time, days db.Days) string {
	start := e.Start.In(now.Location()).Format("15:04")
	if e.End == nil {
		return start + "-now"
	}
	end := e.End.In(now.Location())
	if e.End.After(e.Start) && days.Of(end.Add(-time.Nanosecond)) != day {
		return start + "-" + end.Format("2006-01-02 15:04")
	}
	return start + "-" + end.Format("15:04")
}

// listTask names the task, name [tags], followed by the annotation.
func listTask(t *db.TaskInfo, e *db.TimeEntry) string {
	s := t.Name
	if len(t.Tags) > 0 {
		s += " [" + strings.Join(t.TagNames(), ", ") + "]"
	}
	if e.Annotation != "" {
		s += ": " + e.Annotation
	}
	return s
}
