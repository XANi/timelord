package cmd

import (
	"context"
	"fmt"

	"github.com/urfave/cli/v3"
)

func init() {
	register(stopCommand)
}

func stopCommand(app *App) *cli.Command {
	return &cli.Command{
		Name:  "stop",
		Usage: "stop the running time entry",
		Action: func(ctx context.Context, c *cli.Command) error {
			w := out(c)
			d, err := app.openDB(true)
			if err != nil {
				return err
			}
			defer d.Close()
			now := app.Now()
			stopped, err := d.StopRunning(now)
			if err != nil {
				return err
			}
			if len(stopped) == 0 {
				fmt.Fprintln(w, "nothing is running")
				return nil
			}
			return printStopped(w, d, stopped, now)
		},
	}
}
