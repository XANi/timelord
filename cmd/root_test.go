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
