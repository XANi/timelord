package cmd

import (
	"context"
	"os"
	"testing"

	"github.com/XANi/timelord/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
)

// runListenAddr runs the web command's flag parsing with a stub action and
// returns the resolved listen address.
func runListenAddr(t *testing.T, cfg config.Config, args ...string) string {
	app := &App{Config: cfg}
	c := webCommand(app)
	var got string
	c.Action = func(ctx context.Context, c *cli.Command) error {
		got = listenAddr(app, c)
		return nil
	}
	require.NoError(t, c.Run(context.Background(), append([]string{"web"}, args...)))
	return got
}

func TestListenAddr(t *testing.T) {
	t.Setenv("LISTEN_ADDR", "") // restored after test
	os.Unsetenv("LISTEN_ADDR")
	assert.Equal(t, "127.0.0.1:3001", runListenAddr(t, config.Config{}), "default")
	assert.Equal(t, "10.0.0.1:80", runListenAddr(t, config.Config{Address: "10.0.0.1:80"}), "config")
	assert.Equal(t, "10.0.0.2:80",
		runListenAddr(t, config.Config{Address: "10.0.0.1:80"}, "--listen-addr", "10.0.0.2:80"), "flag over config")
	t.Setenv("LISTEN_ADDR", "10.0.0.3:80")
	assert.Equal(t, "10.0.0.3:80", runListenAddr(t, config.Config{Address: "10.0.0.1:80"}), "env over config")
	t.Setenv("LISTEN_ADDR", "")
	assert.Equal(t, "10.0.0.1:80", runListenAddr(t, config.Config{Address: "10.0.0.1:80"}), "empty env ignored")
}
