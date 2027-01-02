package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/XANi/timelord/db"
	"github.com/XANi/timelord/timespec"
	"github.com/urfave/cli/v3"
)

func init() {
	register(startCommand)
}

func startCommand(app *App) *cli.Command {
	return &cli.Command{
		Name:      "start",
		Usage:     "start a time entry on a task, stopping the running one",
		ArgsUsage: "<task name> [+tag ...] | @N",
		Description: "Uses the active task with this name and tags, or creates it.\n" +
			"Arguments starting with + are tags, the others form the task name.\n" +
			"A task's alias, @3 as shown by list, stands for its name and tags.\n\n" +
			"--from starts the time entry in the past; running time entries are\n" +
			"stopped at that time. With --to as well, it adds a finished time entry\n" +
			"and changes nothing else: the running time entry keeps running. The\n" +
			"time entry goes to the newest task with this name and tags that has\n" +
			"time on the same days, even a done one, else to the active task, else\n" +
			"to a new task. Days end at day_end from the config file (midnight).\n\n" +
			"Times: now, 4h ago, 1h30m ago, 2d ago, 15:04, yesterday 15:04,\n" +
			"2006-01-02 15:04. A time of day is today's.",
		Flags: []cli.Flag{
			&cli.StringSliceFlag{
				Name:    "tag",
				Aliases: []string{"t"},
				Usage:   "tag of the task, repeatable; same as a +tag argument",
			},
			&cli.StringFlag{
				Name:  "from",
				Usage: "start time, in the past: `TIME` such as \"4h ago\" or \"yesterday 15:04\"",
			},
			&cli.StringFlag{
				Name:  "to",
				Usage: "end `TIME`; with --from, adds a finished time entry instead of starting one",
			},
		},
		Action: func(ctx context.Context, c *cli.Command) error {
			w := out(c)
			now := app.Now().Truncate(time.Second)
			from, to, err := startTimes(c, now)
			if err != nil {
				return err
			}
			d, err := app.openDB(true)
			if err != nil {
				return err
			}
			defer d.Close()
			name, tags, err := startTask(w, d, c, now)
			if err != nil {
				return err
			}
			if !to.IsZero() {
				days, err := app.days(now)
				if err != nil {
					return err
				}
				find, entry, err := d.AddTimeEntry(name, tags, from, to, days)
				if err != nil {
					return err
				}
				printFind(w, find, "added the time entry to a new task")
				alias, err := entryAlias(d, entry, now)
				if err != nil {
					return err
				}
				task := "to " + taskLabel(find.Task)
				switch {
				case find.Created && find.Skipped == nil:
					task = "to new task " + taskLabel(find.Task)
				case find.Task.Status == db.StatusDone:
					task = "to done task " + taskLabel(find.Task)
				}
				fmt.Fprintf(w, "added %s %s, %s to %s %s\n", timespec.FormatDuration(to.Sub(from)),
					task, formatClock(from, now), formatClock(to, now), alias)
				return printOverlaps(w, d, entry, now)
			}
			at := now
			if !from.IsZero() {
				at = from
			}
			find, start, err := d.Start(name, tags, at)
			if err != nil {
				return err
			}
			if err := printStart(w, d, find, start, now); err != nil {
				return err
			}
			return printOverlaps(w, d, &start.Entry, now)
		},
	}
}

// startTask returns the task name and tags from the arguments, or those of
// the task an alias refers to (start @3).
func startTask(w io.Writer, d *db.DB, c *cli.Command, now time.Time) (name string, tags []string, err error) {
	args := c.Args().Slice()
	for _, a := range args {
		al, ok := db.ParseAlias(a)
		if !ok {
			continue
		}
		if len(args) > 1 || len(c.StringSlice("tag")) > 0 {
			return "", nil, fmt.Errorf("the alias %s stands for a task's name and tags, so it cannot be combined with others", a)
		}
		if al.IsEntry() {
			return "", nil, fmt.Errorf("%s is a time entry; start takes the alias of a task, @%d", a, al.Task)
		}
		task, _, err := resolveAlias(d, al, now)
		if err != nil {
			return "", nil, err
		}
		return task.Name, task.TagNames(), nil
	}
	name, tags, corrections := taskArgs(args, c.StringSlice("tag"))
	for _, m := range corrections {
		fmt.Fprintln(w, m)
	}
	return name, tags, nil
}

// startTimes parses --from and --to. Both are zero when not given; to is
// set only together with from.
func startTimes(c *cli.Command, now time.Time) (from, to time.Time, err error) {
	if from, err = pastTimeFlag(c, "from", now); err != nil {
		return
	}
	if to, err = pastTimeFlag(c, "to", now); err != nil {
		return
	}
	switch {
	case !to.IsZero() && from.IsZero():
		err = errors.New("--to needs --from")
	case !to.IsZero() && !to.After(from):
		err = fmt.Errorf("--to (%s) must be later than --from (%s)", formatClock(to, now), formatClock(from, now))
	}
	return
}

// pastTimeFlag parses a time option that must not be in the future, cut to
// whole seconds. It is zero when the option is not given.
func pastTimeFlag(c *cli.Command, flag string, now time.Time) (time.Time, error) {
	s := c.String(flag)
	if s == "" {
		return time.Time{}, nil
	}
	t, err := timespec.ParseTime(s, now)
	if err != nil {
		return time.Time{}, fmt.Errorf("--%s: %w", flag, err)
	}
	t = t.Truncate(time.Second)
	if t.After(now) {
		if timespec.IsTimeOfDay(s) {
			return time.Time{}, fmt.Errorf("--%s %q is in the future; for yesterday write \"yesterday %s\"", flag, s, s)
		}
		return time.Time{}, fmt.Errorf("--%s %q is in the future", flag, s)
	}
	return t, nil
}

// printFind tells which task the input was matched to (doc/cli.md#messages).
// newTask says what was done instead when a done or deleted task matched.
func printFind(w io.Writer, find *db.FindResult, newTask string) {
	switch {
	case find.Skipped != nil:
		state := "done"
		if find.Skipped.Deleted {
			state = "deleted"
		}
		if find.SkippedDays != nil {
			state += " (" + find.SkippedDays.String() + ")"
		}
		fmt.Fprintf(w, "%q is %s, %s\n", find.Skipped.Name, state, newTask)
	case !find.Created && find.SpellingDiffers:
		fmt.Fprintf(w, "using existing task %s\n", taskLabel(find.Task))
	}
	for _, tag := range find.NewTags {
		fmt.Fprintf(w, "new tag %q\n", tag)
	}
}

// printStart tells what starting a time entry did (doc/cli.md#messages).
// find is nil when the time entry was started on a known task.
func printStart(w io.Writer, d *db.DB, find *db.FindResult, start *db.StartResult, now time.Time) error {
	verb := "started"
	if find != nil {
		printFind(w, find, "started a new task")
		if find.Created && find.Skipped == nil {
			verb = "started new task"
		}
	}
	if start.Reopened {
		fmt.Fprintf(w, "reopened %q (was stalled)\n", start.Task.Name)
	}
	if err := printStopped(w, d, start.Stopped, now, false); err != nil {
		return err
	}
	at := ""
	if start.Entry.Start.Before(now.Truncate(time.Second)) {
		at = " at " + formatClock(start.Entry.Start, now)
	}
	alias, err := entryAlias(d, &start.Entry, now)
	if err != nil {
		return err
	}
	fmt.Fprintf(w, "%s %s%s %s\n", verb, taskLabel(start.Task), at, alias)
	return nil
}

// printStopped names each stopped time entry's task and how long it ran.
// showEnd adds when it was stopped, if that was before now.
func printStopped(w io.Writer, d *db.DB, stopped []db.TimeEntry, now time.Time, showEnd bool) error {
	for i := range stopped {
		e := &stopped[i]
		task, err := d.GetTask(e.TaskID)
		if err != nil {
			return err
		}
		at := ""
		if showEnd && e.End != nil && e.End.Before(now.Truncate(time.Second)) {
			at = ", at " + formatClock(*e.End, now)
		}
		alias, err := entryAlias(d, e, now)
		if err != nil {
			return err
		}
		fmt.Fprintf(w, "stopped %s after %s%s %s\n", taskLabel(task), timespec.FormatDuration(entryDuration(e, now)), at, alias)
	}
	return nil
}

// printOverlaps names the other time entries that overlap this one, so a
// mistake can be fixed right away; reports highlight overlaps as well
// (doc/reports.md#totals-and-overlapping-time-entries).
func printOverlaps(w io.Writer, d *db.DB, entry *db.TimeEntry, now time.Time) error {
	end := now
	if entry.End != nil {
		end = *entry.End
	}
	others, err := d.ListTimeEntries(db.TimeEntryFilter{From: entry.Start, To: end})
	if err != nil {
		return err
	}
	for i := range others {
		e := &others[i]
		if e.ID == entry.ID || (e.End != nil && !e.End.After(e.Start)) {
			continue
		}
		task, err := d.GetTask(e.TaskID)
		if err != nil {
			return err
		}
		until := "still running"
		if e.End != nil {
			until = "to " + formatClock(*e.End, now)
		}
		alias, err := entryAlias(d, e, now)
		if err != nil {
			return err
		}
		fmt.Fprintf(w, "overlaps time entry of %s, %s %s %s\n", taskLabel(task), formatClock(e.Start, now), until, alias)
	}
	return nil
}
