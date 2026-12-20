// Timelord is a tracking software.
package main

import (
	"context"
	"embed"
	"fmt"
	"os"

	"github.com/XANi/timelord/cmd"
)

var version string

// /* embeds with all files, just dir/ ignores files starting with _ or .
//
//go:embed static templates
var embeddedWebContent embed.FS

func main() {
	app := cmd.New(cmd.Options{
		Version: version,
		WebFS:   embeddedWebContent,
	})
	if err := app.Run(context.Background(), os.Args); err != nil {
		fmt.Fprintf(os.Stderr, "error: %s\n", err)
		os.Exit(1)
	}
}
