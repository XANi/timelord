package cmd

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/XANi/timelord/db"
	"github.com/XANi/timelord/timespec"
	"github.com/urfave/cli/v3"
)

func init() {
	register(stopCommand)
}

func stopCommand(app *App) *cli.Command {
	return &cli.Command{
		Name:  "stop",
		Usage: "stop the running time entry",
		Description: "Stops the running time entry now, or in the past when it was left\n" +
			"running by mistake: at --to, or --after it has run that long.\n\n" +
			"Times: now, 4h ago, 1h30m ago, 15:04, yesterday 15:04,\n" +
			"2006-01-02 15:04. A time of day is today's.\n" +
			"Durations: 45m, 1h30m, 1.5h, 2d.",
		Flags: []cli.Flag{
			&cli.StringFlag{
				Name:  "to",
				Usage: "stop at `TIME` in the past, such as \"16:30\" or \"2h ago\"",
			},
			&cli.StringFlag{
				Name:  "after",
				Usage: "stop when the time entry has run for `DURATION`, such as 1h or 1h30m",
			},
		},
		Action: func(ctx context.Context, c *cli.Command) error {
			w := out(c)
			now := app.Now().Truncate(time.Second)
			end, err := stopEnd(c, now)
			if err != nil {
				return err
			}
			d, err := app.openDB(true)
			if err != nil {
				return err
			}
			defer d.Close()
			stopped, err := d.StopRunningAt(end)
			if err != nil {
				return err
			}
			if len(stopped) == 0 {
				fmt.Fprintln(w, "nothing is running")
				return nil
			}
			return printStopped(w, d, stopped, now, true)
		},
	}
}

// stopEnd returns when each running time entry is stopped, from --to or
// --after; now without them. The times are checked against each time
// entry's start, so that nothing is stopped before it started or in the
// future.
func stopEnd(c *cli.Command, now time.Time) (func(e db.TimeEntry) (time.Time, error), error) {
	to, err := pastTimeFlag(c, "to", now)
	if err != nil {
		return nil, err
	}
	after := c.String("after")
	switch {
	case !to.IsZero() && after != "":
		return nil, errors.New("--to and --after cannot be used together")
	case !to.IsZero():
		return func(e db.TimeEntry) (time.Time, error) {
			if to.Before(e.Start) {
				return time.Time{}, fmt.Errorf("--to (%s) is before the running time entry started (%s)",
					formatClock(to, now), formatClock(e.Start, now))
			}
			return to, nil
		}, nil
	case after != "":
		d, err := timespec.ParseDuration(after)
		if err != nil {
			return nil, fmt.Errorf("--after: %w", err)
		}
		if d <= 0 {
			return nil, fmt.Errorf("--after %q must be longer than 0s", after)
		}
		return func(e db.TimeEntry) (time.Time, error) {
			end := e.Start.Add(d)
			if end.After(now) {
				return time.Time{}, fmt.Errorf("--after %s is in the future: the time entry started at %s and has run for %s",
					timespec.FormatDuration(d), formatClock(e.Start, now), timespec.FormatDuration(now.Sub(e.Start)))
			}
			return end, nil
		}, nil
	}
	return func(e db.TimeEntry) (time.Time, error) {
		if now.Before(e.Start) {
			return e.Start, nil
		}
		return now, nil
	}, nil
}
