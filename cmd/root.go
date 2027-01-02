// Package cmd contains the CLI of the application.
//
// Every subcommand lives in its own file in this package and registers itself
// from an init() function via register(); New() picks all of them up.
package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/XANi/go-yamlcfg"
	"github.com/XANi/timelord/config"
	"github.com/XANi/timelord/db"
	"github.com/urfave/cli/v3"
	"go.uber.org/zap"
)

// Options are passed from main into the CLI.
type Options struct {
	Version string
	// WebFS is the filesystem containing the static/ and templates/ directories
	// embedded into the binary
	WebFS fs.FS
}

// App holds state shared between all subcommands.
// Fields are populated in the root command's Before hook, so subcommands
// must only access them when their Action runs, not when they are built.
type App struct {
	Options
	Log    *zap.SugaredLogger
	Config config.Config
	// ConfigFile is the path config was loaded from (it might not exist)
	ConfigFile string
	// DBFile is the resolved database path: --db-file flag, then db_file
	// from config, then the default; its parent directory exists.
	DBFile string
	// Now returns the current time; its location is the time zone output
	// is shown in. Tests replace it.
	Now func() time.Time
}

// commandFactory builds a subcommand bound to the shared App.
type commandFactory func(app *App) *cli.Command

var commands []commandFactory

// register adds a subcommand; call it from init() in the subcommand's file.
func register(f commandFactory) {
	commands = append(commands, f)
}

// New builds the root command with all registered subcommands.
func New(opts Options) *cli.Command {
	return newApp(opts).command()
}

func newApp(opts Options) *App {
	return &App{
		Options: opts,
		Log:     newLogger(false),
		Now:     time.Now,
	}
}

func (app *App) command() *cli.Command {
	opts := app.Options
	// errors are reported in Before; here it is only the default shown in help
	defaultDBFile, _ := config.DefaultDBFile()
	root := &cli.Command{
		Name:                      "timelord",
		Usage:                     "tracking software",
		Version:                   opts.Version,
		DisableSliceFlagSeparator: true,
		// commands may be abbreviated to any unique prefix: "sh" is show
		PrefixMatchCommands: true,
		SuggestCommandFunc:  prefixCommand,
		Flags: []cli.Flag{
			&cli.BoolFlag{
				Name:    "debug",
				Aliases: []string{"d"},
				Usage:   "enable debug logs",
			},
			&cli.StringFlag{
				Name:  "db-file",
				Value: defaultDBFile,
				Usage: "path to the database file; overrides db_file from config",
			},
		},
		// without a command it shows what is being tracked
		Action: func(ctx context.Context, c *cli.Command) error {
			if c.Args().Present() {
				name := c.Args().First()
				if matches := commandsWithPrefix(c.Commands, name); len(matches) > 1 {
					return fmt.Errorf("ambiguous command %q: %s", name, strings.Join(matches, ", "))
				}
				return fmt.Errorf("unknown command %q, see timelord --help", name)
			}
			return app.show(out(c), "")
		},
		Before: func(ctx context.Context, c *cli.Command) (context.Context, error) {
			if c.Bool("debug") {
				app.Log = newLogger(true)
				app.Log.Debug("debug enabled")
			}
			app.Log.Debugf("starting %s version: %s", c.Name, opts.Version)
			if err := app.loadConfig(); err != nil {
				return ctx, err
			}
			if err := app.resolveDBFile(c); err != nil {
				return ctx, err
			}
			return ctx, nil
		},
	}
	for _, f := range commands {
		sub := f(app)
		// a tag may contain a comma, so repeated flags are never split on
		// it; urfave/cli takes this setting from the command being run
		sub.DisableSliceFlagSeparator = true
		root.Commands = append(root.Commands, sub)
	}
	sort.Slice(root.Commands, func(i, j int) bool {
		return root.Commands[i].Name < root.Commands[j].Name
	})
	return root
}

// prefixCommand resolves an abbreviated command: an exact name, or else a
// prefix of exactly one command's names. Anything else is returned as it
// is, so it stays unknown. It replaces urfave/cli's default, which picks
// the most similar name even for a typo and could run the wrong command.
func prefixCommand(commands []*cli.Command, provided string) string {
	for _, c := range commands {
		if slices.Contains(c.Names(), provided) {
			return provided
		}
	}
	if matches := commandsWithPrefix(commands, provided); len(matches) == 1 {
		return matches[0]
	}
	return provided
}

// commandsWithPrefix returns the names of the commands that have a name
// starting with prefix.
func commandsWithPrefix(commands []*cli.Command, prefix string) []string {
	var matches []string
	for _, c := range commands {
		if c.Hidden {
			continue
		}
		for _, name := range c.Names() {
			if prefix != "" && strings.HasPrefix(name, prefix) {
				matches = append(matches, c.Name)
				break
			}
		}
	}
	return matches
}

// loadConfig creates the config directory and loads the config file if it exists.
func (app *App) loadConfig() error {
	cfgFile, err := config.DefaultConfigFile()
	if err != nil {
		return err
	}
	app.ConfigFile = cfgFile
	if err := config.EnsureParentDir(cfgFile); err != nil {
		return err
	}
	if _, err := os.Stat(cfgFile); errors.Is(err, os.ErrNotExist) {
		app.Log.Debugf("config file %s not found, using defaults", cfgFile)
		return nil
	}
	if err := yamlcfg.LoadConfig([]string{cfgFile}, &app.Config); err != nil {
		return fmt.Errorf("error loading config %s: %w", cfgFile, err)
	}
	app.Log.Debugf("loaded config from %s", cfgFile)
	return nil
}

// resolveDBFile picks the database path and creates its directory.
func (app *App) resolveDBFile(c *cli.Command) error {
	switch {
	case c.IsSet("db-file"):
		app.DBFile = c.String("db-file")
	case app.Config.DBFile != "":
		app.DBFile = app.Config.DBFile
	default:
		dbFile, err := config.DefaultDBFile()
		if err != nil {
			return err
		}
		app.DBFile = dbFile
	}
	if err := config.EnsureParentDir(app.DBFile); err != nil {
		return err
	}
	app.Log.Debugf("using database %s", app.DBFile)
	return nil
}

// openDB opens the database. writes declares whether the command changes
// data, which decides when it syncs (doc/sync.md#sync-directory-location-and-timing);
// sync is not implemented yet, so it is not used.
func (app *App) openDB(writes bool) (*db.DB, error) {
	return db.New(db.Config{Path: app.DBFile, Logger: app.Log})
}

// days maps times to days with day_end from the config file, in now's time
// zone (doc/reports.md#days).
func (app *App) days(now time.Time) (db.Days, error) {
	days := db.Days{Location: now.Location()}
	if app.Config.DayEnd != "" {
		end, err := db.ParseTimeOfDay(app.Config.DayEnd)
		if err != nil {
			return db.Days{}, fmt.Errorf("day_end in %s: %w", app.ConfigFile, err)
		}
		days.End = end
	}
	return days, nil
}

// weekStart is the day weeks start on: week_start from the config file,
// Monday by default.
func (app *App) weekStart() (time.Weekday, error) {
	if app.Config.WeekStart == "" {
		return time.Monday, nil
	}
	in := strings.ToLower(strings.TrimSpace(app.Config.WeekStart))
	for d := time.Sunday; d <= time.Saturday; d++ {
		name := strings.ToLower(d.String())
		if in == name || in == name[:3] {
			return d, nil
		}
	}
	return 0, fmt.Errorf("week_start in %s: invalid day %q, expected a day of the week such as monday", app.ConfigFile, app.Config.WeekStart)
}

// out is where a command prints its output.
func out(c *cli.Command) io.Writer {
	return c.Root().Writer
}
