package config

import (
	"fmt"
	"os"
	"path/filepath"
)

const appName = "timelord"

type Config struct {
	// Address is the address the web server listens on
	Address string `yaml:"address"`
	// DBFile is the path to the SQLite database file
	DBFile string `yaml:"db_file"`
	// ShowTemplate is the Go template `timelord show` prints with
	// (doc/cli.md#show); empty means the built-in one.
	ShowTemplate string `yaml:"show_template"`
	// DayEnd is the time of day, "15:04", at which one day ends and the
	// next begins (doc/reports.md#days); empty means midnight.
	DayEnd string `yaml:"day_end"`
	// GroupBy lists the tag prefixes reports group tasks by, in order
	// (doc/reports.md#grouping-soft-hierarchy).
	GroupBy []string `yaml:"group_by"`
	// WeekStart is the day weeks start on, such as "monday" or "sun"
	// (doc/cli.md#list); empty means Monday.
	WeekStart string `yaml:"week_start"`
}

// DefaultConfigFile returns $XDG_CONFIG_HOME/timelord/timelord.yaml,
// falling back to ~/.config/timelord/timelord.yaml.
func DefaultConfigFile() (string, error) {
	dir, err := xdgDir("XDG_CONFIG_HOME", ".config")
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, appName, appName+".yaml"), nil
}

// DefaultDBFile returns $XDG_DATA_HOME/timelord/timelord.sqlite3,
// falling back to ~/.local/share/timelord/timelord.sqlite3.
func DefaultDBFile() (string, error) {
	dir, err := xdgDir("XDG_DATA_HOME", filepath.Join(".local", "share"))
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, appName, appName+".sqlite3"), nil
}

// xdgDir returns the value of the env variable or, if it is unset or empty,
// the fallback directory relative to the user's home.
func xdgDir(env string, homeFallback string) (string, error) {
	if dir := os.Getenv(env); dir != "" {
		return dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("$%s not set and could not determine home directory: %w", env, err)
	}
	return filepath.Join(home, homeFallback), nil
}

// EnsureParentDir creates the directory containing the given file.
func EnsureParentDir(file string) error {
	dir := filepath.Dir(file)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("could not create directory %s: %w", dir, err)
	}
	return nil
}
