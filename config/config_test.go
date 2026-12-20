package config

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDefaultPathsXDG(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "/xdg/config")
	t.Setenv("XDG_DATA_HOME", "/xdg/data")
	cfg, err := DefaultConfigFile()
	require.NoError(t, err)
	assert.Equal(t, "/xdg/config/timelord/timelord.yaml", cfg)
	db, err := DefaultDBFile()
	require.NoError(t, err)
	assert.Equal(t, "/xdg/data/timelord/timelord.sqlite3", db)
}

func TestDefaultPathsHomeFallback(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("HOME", "/home/test")
	cfg, err := DefaultConfigFile()
	require.NoError(t, err)
	assert.Equal(t, "/home/test/.config/timelord/timelord.yaml", cfg)
	db, err := DefaultDBFile()
	require.NoError(t, err)
	assert.Equal(t, "/home/test/.local/share/timelord/timelord.sqlite3", db)
}

func TestEnsureParentDir(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, EnsureParentDir(filepath.Join(dir, "a", "b", "file")))
	assert.DirExists(t, filepath.Join(dir, "a", "b"))
}
