package cmd

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/XANi/timelord/db"
	"github.com/urfave/cli/v3"
)

func init() {
	register(startCommand)
}

func startCommand(app *App) *cli.Command {
	return &cli.Command{
		Name:      "start",
		Usage:     "start a time entry on a task, stopping the running one",
		ArgsUsage: "<task name> [+tag ...]",
		Description: "Uses the active task with this name and tags, or creates it.\n" +
			"Arguments starting with + are tags, the others form the task name.",
		Flags: []cli.Flag{
			&cli.StringSliceFlag{
				Name:    "tag",
				Aliases: []string{"t"},
				Usage:   "tag of the task, repeatable; same as a +tag argument",
			},
		},
		Action: func(ctx context.Context, c *cli.Command) error {
			w := out(c)
			name, tags, corrections := taskArgs(c.Args().Slice(), c.StringSlice("tag"))
			for _, m := range corrections {
				fmt.Fprintln(w, m)
			}
			d, err := app.openDB(true)
			if err != nil {
				return err
			}
			defer d.Close()
			now := app.Now()
			find, start, err := d.Start(name, tags, now)
			if err != nil {
				return err
			}
			return printStart(w, d, find, start, now)
		},
	}
}

// printStart tells what starting a time entry did (doc/cli.md#messages).
// find is nil when the time entry was started on a known task.
func printStart(w io.Writer, d *db.DB, find *db.FindResult, start *db.StartResult, now time.Time) error {
	verb := "started"
	if find != nil {
		switch {
		case find.Skipped != nil:
			state := "done"
			if find.Skipped.Deleted {
				state = "deleted"
			}
			fmt.Fprintf(w, "%q is %s, started a new task\n", find.Skipped.Name, state)
		case find.Created:
			verb = "started new task"
		case find.SpellingDiffers:
			fmt.Fprintf(w, "using existing task %s\n", taskLabel(find.Task))
		}
		for _, tag := range find.NewTags {
			fmt.Fprintf(w, "new tag %q\n", tag)
		}
	}
	if start.Reopened {
		fmt.Fprintf(w, "reopened %q (was stalled)\n", start.Task.Name)
	}
	if err := printStopped(w, d, start.Stopped, now); err != nil {
		return err
	}
	fmt.Fprintf(w, "%s %s\n", verb, taskLabel(start.Task))
	return nil
}

// printStopped names each stopped time entry's task and how long it ran.
func printStopped(w io.Writer, d *db.DB, stopped []db.TimeEntry, now time.Time) error {
	for i := range stopped {
		e := &stopped[i]
		task, err := d.GetTask(e.TaskID)
		if err != nil {
			return err
		}
		fmt.Fprintf(w, "stopped %s after %s\n", taskLabel(task), formatDuration(entryDuration(e, now)))
	}
	return nil
}
