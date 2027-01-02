package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/XANi/timelord/db"
	"github.com/XANi/timelord/report"
	"github.com/XANi/timelord/report/xlsx"
	"github.com/XANi/timelord/timespec"
	"github.com/urfave/cli/v3"
)

func init() {
	register(reportCommand)
}

func reportCommand(app *App) *cli.Command {
	return &cli.Command{
		Name:      "report",
		Usage:     "write a report of the time spent, as an .xlsx file",
		ArgsUsage: "[" + strings.Join(periods, " | ") + "]",
		Description: "Reports this month up to today by default. A period reports that whole\n" +
			"period; --from and --to take a day (2026-12-01, today, yesterday),\n" +
			"counted whole, or a time as in start --from. Days end at day_end and\n" +
			"weeks start on week_start (monday) from the config file.\n\n" +
			"--tag keeps the tasks with any of the given tags, --exclude then drops\n" +
			"the tasks with any of those; \"client:*\" matches every client: tag.\n" +
			"--group-by groups by tag prefixes, in order (config: group_by).",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "from", Usage: "first `DAY` (or time) of the report"},
			&cli.StringFlag{Name: "to", Usage: "last `DAY` of the report, included (or the time it ends)"},
			&cli.StringFlag{Name: "month", Usage: "report the `MONTH` YYYY-MM; instead of --from and --to"},
			&cli.StringSliceFlag{
				Name:    "tag",
				Aliases: []string{"t"},
				Usage:   "only tasks with this `TAG` or pattern (client:*); repeatable, any matches",
			},
			&cli.StringSliceFlag{
				Name:    "exclude",
				Aliases: []string{"x"},
				Usage:   "leave out tasks with this `TAG` or pattern; repeatable",
			},
			&cli.StringSliceFlag{
				Name:  "group-by",
				Usage: "group by tag `PREFIX`; repeatable or comma separated, overrides group_by",
			},
			&cli.StringFlag{
				Name:     "output",
				Aliases:  []string{"o"},
				Usage:    "write to `FILE`; the format comes from its extension: .xlsx",
				Required: true,
			},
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
			from, to, err := reportBounds(c, now, days, weekStart)
			if err != nil {
				return err
			}
			output := c.String("output")
			if ext := strings.ToLower(filepath.Ext(output)); ext != ".xlsx" {
				return fmt.Errorf("cannot write %q: only .xlsx reports exist so far", output)
			}
			groupBy := app.Config.GroupBy
			if c.IsSet("group-by") {
				groupBy = nil
				for _, g := range c.StringSlice("group-by") {
					for _, p := range strings.Split(g, ",") {
						if p = strings.TrimSpace(p); p != "" {
							groupBy = append(groupBy, p)
						}
					}
				}
			}

			d, err := app.openDB(false)
			if err != nil {
				return err
			}
			defer d.Close()
			r, err := report.Build(d, report.Query{
				From: from, To: to, Now: now, Days: days,
				Include: c.StringSlice("tag"), Exclude: c.StringSlice("exclude"),
				GroupBy: groupBy,
			})
			if err != nil {
				return err
			}
			if err := writeFile(output, func(f *os.File) error { return xlsx.Write(f, r) }); err != nil {
				return err
			}
			tasks := "tasks"
			if len(r.Tasks) == 1 {
				tasks = "task"
			}
			summary := fmt.Sprintf("wrote %s: %d %s, %s", output, len(r.Tasks), tasks, timespec.FormatDuration(r.Root.Time))
			if r.Root.Deleted > 0 {
				summary += fmt.Sprintf(" (deleted tasks: %s)", timespec.FormatDuration(r.Root.Deleted))
			}
			fmt.Fprintln(out(c), summary)
			return nil
		},
	}
}

// reportBounds returns the report's [from, to) from the period argument,
// --month, or --from and --to; this month up to the end of today by default.
func reportBounds(c *cli.Command, now time.Time, days db.Days, weekStart time.Weekday) (from, to time.Time, err error) {
	today := days.Of(now)
	switch args := c.Args().Slice(); {
	case len(args) > 1:
		return from, to, fmt.Errorf("report takes one period, got %q", strings.Join(args, " "))
	case len(args) == 1 && (c.IsSet("month") || c.IsSet("from") || c.IsSet("to")):
		return from, to, fmt.Errorf("%s cannot be used with --month, --from or --to", args[0])
	case len(args) == 1:
		return periodBounds(args[0], now, days, weekStart)
	}
	if m := c.String("month"); m != "" {
		if c.IsSet("from") || c.IsSet("to") {
			return from, to, errors.New("--month cannot be used with --from or --to")
		}
		t, err := time.Parse("2006-01", m)
		if err != nil {
			return from, to, fmt.Errorf("--month: invalid month %q, expected YYYY-MM", m)
		}
		first := db.DateOf(t)
		next := db.DateOf(t.AddDate(0, 1, 0))
		return days.Start(first), days.Start(next), nil
	}
	from = days.Start(db.Date{Year: today.Year, Month: today.Month, Day: 1})
	to = days.Start(today.AddDays(1))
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
		return from, to, fmt.Errorf("--to (%s) must be later than --from (%s)",
			to.Format("2006-01-02 15:04"), from.Format("2006-01-02 15:04"))
	}
	return from, to, nil
}

// reportBound reads a day, which counts whole (its start for --from, the
// start of the next day for --to), or a time as in timespec.ParseTime.
func reportBound(s string, now time.Time, days db.Days, end bool) (time.Time, error) {
	var day db.Date
	switch in := strings.ToLower(strings.TrimSpace(s)); in {
	case "today":
		day = days.Of(now)
	case "yesterday":
		day = days.Of(now).AddDays(-1)
	default:
		d, err := db.ParseDate(in)
		if err != nil {
			return timespec.ParseTime(s, now)
		}
		day = d
	}
	if end {
		day = day.AddDays(1)
	}
	return days.Start(day), nil
}

// writeFile writes a file through fn, removing it again if fn fails.
func writeFile(path string, fn func(f *os.File) error) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := fn(f); err != nil {
		f.Close()
		os.Remove(path)
		return err
	}
	return f.Close()
}
