package cmd

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/XANi/timelord/db"
	"github.com/urfave/cli/v3"
)

func init() {
	register(deleteCommand)
}

func deleteCommand(app *App) *cli.Command {
	return &cli.Command{
		Name:      "delete",
		Usage:     "delete time entries or tasks by their aliases",
		ArgsUsage: "@N-M | @N ...",
		Description: "Takes the aliases shown by list, show, start and stop:\n" +
			"  @3-2   deletes that time entry; it is hidden everywhere, reports\n" +
			"         included. This is for removing mistakes.\n" +
			"  @3     deletes task @3; reports still show it and its time entries,\n" +
			"         apart from the other tasks' time.\n" +
			"All aliases are checked before anything is deleted.",
		Action: func(ctx context.Context, c *cli.Command) error {
			args := c.Args().Slice()
			if len(args) == 0 {
				return errors.New("give the alias of a time entry (@3-2) or a task (@3), as shown by list")
			}
			now := app.Now().Truncate(time.Second)
			var aliases []db.Alias
			seen := map[db.Alias]bool{}
			for _, a := range args {
				al, ok := db.ParseAlias(a)
				if !ok {
					return fmt.Errorf("%q is not an alias; they look like @3-2 (a time entry) or @3 (a task)", a)
				}
				if !seen[al] {
					seen[al] = true
					aliases = append(aliases, al)
				}
			}
			d, err := app.openDB(true)
			if err != nil {
				return err
			}
			defer d.Close()

			type target struct {
				al    db.Alias
				task  *db.TaskInfo
				entry *db.TimeEntry
			}
			var targets []target
			for _, al := range aliases {
				task, entry, err := resolveAlias(d, al, now)
				if err != nil {
					return err
				}
				switch {
				case entry != nil && entry.Deleted:
					return fmt.Errorf("time entry of %s is already deleted %s", taskLabel(task), al)
				case entry == nil && task.Deleted:
					return fmt.Errorf("task %s is already deleted %s", taskLabel(task), al)
				}
				targets = append(targets, target{al, task, entry})
			}

			w := out(c)
			for _, t := range targets {
				if t.entry == nil {
					if _, err := d.DeleteTask(t.task.ID); err != nil {
						return err
					}
					fmt.Fprintf(w, "deleted task %s %s\n", taskLabel(t.task), t.al)
					continue
				}
				if _, err := d.DeleteTimeEntry(t.entry.ID); err != nil {
					return err
				}
				until := "still running"
				if t.entry.End != nil {
					until = "to " + formatClock(*t.entry.End, now)
				}
				fmt.Fprintf(w, "deleted time entry of %s, %s %s %s\n", taskLabel(t.task), formatClock(t.entry.Start, now), until, t.al)
			}
			return nil
		},
	}
}
