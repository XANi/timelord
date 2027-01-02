package cmd

import (
	"context"
	"errors"
	"fmt"

	"github.com/XANi/timelord/db"
	"github.com/urfave/cli/v3"
)

func init() {
	register(continueCommand)
}

func continueCommand(app *App) *cli.Command {
	return &cli.Command{
		Name:  "continue",
		Usage: "start a new time entry on the task of the last time entry",
		Description: "Does nothing if a time entry is running. If that task is done or deleted,\n" +
			"works like start with its name and tags: uses an active task with the same\n" +
			"name and tags, or creates a new one.",
		Action: func(ctx context.Context, c *cli.Command) error {
			w := out(c)
			d, err := app.openDB(true)
			if err != nil {
				return err
			}
			defer d.Close()
			running, err := d.RunningTimeEntries()
			if err != nil {
				return err
			}
			now := app.Now()
			for _, e := range running {
				task, err := d.GetTask(e.TaskID)
				if err != nil {
					return err
				}
				alias, err := entryAlias(d, &e, now)
				if err != nil {
					return err
				}
				fmt.Fprintf(w, "%s is already running %s\n", taskLabel(task), alias)
			}
			if len(running) > 0 {
				return nil
			}
			last, err := d.LastTimeEntry()
			if errors.Is(err, db.ErrNotFound) {
				return errors.New("nothing to continue, there are no time entries yet")
			}
			if err != nil {
				return err
			}
			task, err := d.GetTask(last.TaskID)
			if err != nil {
				return err
			}
			if task.Deleted || task.Status == db.StatusDone {
				find, start, err := d.Start(task.Name, task.TagNames(), now)
				if err != nil {
					return err
				}
				return printStart(w, d, find, start, now)
			}
			start, err := d.StartTimeEntry(task.ID, now)
			if err != nil {
				return err
			}
			return printStart(w, d, nil, start, now)
		},
	}
}
