package cmd

import (
	"context"
	"fmt"
	"net/http"
	_ "net/http/pprof"
	"os"

	"github.com/XANi/timelord/web"
	"github.com/efigence/go-mon"
	"github.com/urfave/cli/v3"
)

const defaultListenAddr = "127.0.0.1:3001"

func init() {
	register(webCommand)
}

func webCommand(app *App) *cli.Command {
	return &cli.Command{
		Name:  "web",
		Usage: "run web server",
		Flags: []cli.Flag{
			&cli.StringFlag{
				Name:  "listen-addr",
				Value: defaultListenAddr,
				Usage: "Listen addr; overrides address from config",
				Sources: cli.NewValueSourceChain(
					cli.EnvVar("LISTEN_ADDR"),
				),
			},
			&cli.StringFlag{
				Name:  "pprof-addr",
				Value: "",
				Usage: "address to run pprof on, disabled by default",
			},
		},
		Action: func(ctx context.Context, c *cli.Command) error {
			log := app.Log
			defer log.Sync()
			log.Infof("starting timelord web server, version %s", app.Version)
			// register internal stats
			mon.RegisterGcStats()

			webDir := app.WebFS
			if isDir("./static") && isDir("./templates") {
				webDir = os.DirFS(".")
				log.Infof(`detected directories "static" and "templates", using local static files instead of ones embedded in binary`)
			}
			w, err := web.New(web.Config{
				Logger:     log,
				ListenAddr: listenAddr(app, c),
			}, webDir)
			if err != nil {
				return fmt.Errorf("error starting web listener: %w", err)
			}
			if addr := c.String("pprof-addr"); len(addr) > 0 {
				log.Infof("listening pprof on %s", addr)
				go func() {
					log.Errorf("failed to start debug listener: %s (ignoring)", http.ListenAndServe(addr, nil))
				}()
			}
			return w.Run()
		},
	}
}

func isDir(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}

// listenAddr picks the listen address: --listen-addr flag (or $LISTEN_ADDR),
// then address from config, then the default. Empty values count as unset.
func listenAddr(app *App, c *cli.Command) string {
	if addr := c.String("listen-addr"); c.IsSet("listen-addr") && addr != "" {
		return addr
	}
	if app.Config.Address != "" {
		return app.Config.Address
	}
	return defaultListenAddr
}
