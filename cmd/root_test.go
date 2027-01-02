package cmd

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNewRegistersSubcommands(t *testing.T) {
	root := New(Options{Version: "test"})
	names := map[string]bool{}
	for _, c := range root.Commands {
		assert.NotEmpty(t, c.Name)
		assert.False(t, names[c.Name], "duplicate subcommand %q", c.Name)
		names[c.Name] = true
	}
	assert.True(t, names["web"], "web subcommand not registered")
}

func TestAbbreviatedCommands(t *testing.T) {
	tc := newTestCLI(t)
	assert.Equal(t, "started new task \"a\" @1-1\n", tc.at("09:00").ok("sta", "a"))
	assert.Equal(t, tc.ok("show"), tc.ok("sh"))
	assert.Equal(t, "stopped \"a\" after 1h0m0s @1-1\n", tc.at("10:00").ok("sto"))
	assert.Contains(t, tc.ok("l", ":today"), "@1-1  09:00-10:00")
	assert.Equal(t, "started \"a\" @1-2\n", tc.ok("cont"))
	assert.Equal(t, "deleted time entry of \"a\", 10:00 still running @1-2\n", tc.ok("del", "@1-2"))

	_, err := tc.run("st")
	assert.EqualError(t, err, `ambiguous command "st": start, stop`)
	_, err = tc.run("s")
	assert.EqualError(t, err, `ambiguous command "s": show, start, stop`)
	_, err = tc.run("stat")
	assert.EqualError(t, err, `unknown command "stat", see timelord --help`, "no guessing at typos")
	_, err = tc.run("sotp")
	assert.EqualError(t, err, `unknown command "sotp", see timelord --help`)
}
