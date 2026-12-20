package cmd

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/XANi/timelord/db"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testCLI runs commands against a fresh config and database, with a clock
// the test sets.
type testCLI struct {
	t   *testing.T
	now time.Time
}

func newTestCLI(t *testing.T) *testCLI {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(dir, "data"))
	return &testCLI{t: t, now: time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)}
}

func (tc *testCLI) at(clock string) *testCLI {
	tc.t.Helper()
	t, err := time.Parse("15:04", clock)
	require.NoError(tc.t, err)
	tc.now = time.Date(2026, 12, 20, t.Hour(), t.Minute(), 0, 0, time.UTC)
	return tc
}

func (tc *testCLI) run(args ...string) (string, error) {
	app := newApp(Options{Version: "test"})
	app.Now = func() time.Time { return tc.now }
	root := app.command()
	var buf bytes.Buffer
	root.Writer = &buf
	err := root.Run(context.Background(), append([]string{"timelord"}, args...))
	return buf.String(), err
}

func (tc *testCLI) ok(args ...string) string {
	tc.t.Helper()
	out, err := tc.run(args...)
	require.NoError(tc.t, err, "timelord %v", args)
	return out
}

func (tc *testCLI) writeConfig(yaml string) {
	path := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "timelord", "timelord.yaml")
	require.NoError(tc.t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(tc.t, os.WriteFile(path, []byte(yaml), 0o644))
}

// withDB gives direct access to the database, for edits that have no
// command yet.
func (tc *testCLI) withDB(fn func(d *db.DB)) {
	d, err := db.New(db.Config{Path: filepath.Join(os.Getenv("XDG_DATA_HOME"), "timelord", "timelord.sqlite3")})
	require.NoError(tc.t, err)
	defer d.Close()
	fn(d)
}

func TestStartStopShowContinue(t *testing.T) {
	tc := newTestCLI(t)
	assert.Equal(t, "no task is being tracked\n", tc.ok("show"))
	_, err := tc.run("continue")
	assert.ErrorContains(t, err, "nothing to continue")
	_, err = tc.run("start", "+client:a")
	assert.ErrorIs(t, err, db.ErrEmptyName)

	assert.Equal(t,
		"new tag \"client:a\"\n"+
			"started new task \"installing server\" [client:a]\n",
		tc.at("10:00").ok("start", "installing", "server", "+client:a"))
	assert.Equal(t,
		"installing server [client:a]\n"+
			"started 10:00, running, total 1h30m0s, current 1h30m0s\n",
		tc.at("11:30").ok("show"))

	// flags may follow the name; different spelling uses the existing task
	assert.Equal(t,
		"using existing task \"installing server\" [client:a]\n"+
			"stopped \"installing server\" [client:a] after 2h0m0s\n"+
			"started \"installing server\" [client:a]\n",
		tc.at("12:00").ok("start", "Installing", "-t", "Client: A", "Server"))
	assert.Equal(t,
		"stopped \"installing server\" [client:a] after 30m0s\n"+
			"started new task \"other\"\n",
		tc.at("12:30").ok("start", "other"))

	assert.Equal(t, "stopped \"other\" after 30m0s\n", tc.at("13:00").ok("stop"))
	assert.Equal(t, "nothing is running\n", tc.ok("stop"))
	assert.Equal(t,
		"no task is being tracked\n"+
			"last: other\n"+
			"started 12:30, stopped 13:00, total 30m0s, current 30m0s\n",
		tc.at("14:00").ok("show"))

	assert.Equal(t, "started \"other\"\n", tc.ok("continue"))
	assert.Equal(t, "\"other\" is already running\n", tc.ok("continue"))
	assert.Equal(t, "other 1h30m0s running\n",
		tc.at("15:00").ok("show", "--template", `{{.Last.Name}} {{dur .Last.Total}}{{if .Last.Running}} running{{end}}`))

	// a done task is not continued, start rules apply
	tc.ok("stop")
	tc.withDB(func(d *db.DB) {
		last, err := d.LastTimeEntry()
		require.NoError(t, err)
		_, err = d.SetTaskStatus(last.TaskID, db.StatusDone, false)
		require.NoError(t, err)
	})
	assert.Equal(t,
		"\"other\" is done, started a new task\n"+
			"started \"other\"\n",
		tc.at("16:00").ok("continue"))
	assert.Equal(t, "0s open\n",
		tc.ok("show", "--template", "{{dur .Last.Total}} {{.Last.Status}}\n"), "total is of the new task only")
}

func TestStartMessages(t *testing.T) {
	tc := newTestCLI(t)
	tc.at("09:00").ok("start", "TaskA", "+project:A")
	tc.withDB(func(d *db.DB) {
		last, err := d.LastTimeEntry()
		require.NoError(t, err)
		_, err = d.SetTaskStatus(last.TaskID, db.StatusStalled, false)
		require.NoError(t, err)
	})
	tc.at("10:00").ok("start", "other", "task")
	// the example in doc/cli.md#messages
	assert.Equal(t,
		"corrected tag \"project;a\" to \"project:a\"\n"+
			"using existing task \"TaskA\" [project:A]\n"+
			"reopened \"TaskA\" (was stalled)\n"+
			"stopped \"other task\" after 1h20m0s\n"+
			"started \"TaskA\" [project:A]\n",
		tc.at("11:20").ok("start", "taska", "+project;a"))

	_, err := tc.run("start", "x", "+:a")
	assert.ErrorContains(t, err, `invalid tag ":a": empty prefix`)
	tc.ok("stop")
	assert.Equal(t,
		"new tag \"note:a,b\"\n"+
			"started new task \"x\" [note:a,b]\n",
		tc.ok("start", "x", "-t", "note:a,b"), "commas do not separate tags")
}

func TestShowTemplateSources(t *testing.T) {
	tc := newTestCLI(t)
	tc.at("10:00").ok("start", "a", "+t1", "+t2")
	tc.at("11:05")

	tc.writeConfig("show_template: '{{with .Current}}{{.Name}}|{{join .Tags \",\"}}|{{.Start.Format \"15:04\"}}|{{dur .Duration}}{{end}}'\n")
	assert.Equal(t, "a|t1,t2|10:00|1h5m0s\n", tc.ok("show"), "from config")
	assert.Equal(t, "flag\n", tc.ok("show", "--template", "flag"), "flag over config")

	_, err := tc.run("show", "--template", "{{.Current.Nope}}")
	assert.ErrorContains(t, err, "show template")
	_, err = tc.run("show", "--template", "{{if}}")
	assert.ErrorContains(t, err, "invalid show template")
}

func TestShowOnOtherDay(t *testing.T) {
	tc := newTestCLI(t)
	tc.at("23:00").ok("start", "night")
	tc.now = tc.now.Add(2 * time.Hour)
	assert.Equal(t,
		"night\n"+
			"started 2026-12-20 23:00, running, total 2h0m0s, current 2h0m0s\n",
		tc.ok("show"))
}

func TestTaskArgs(t *testing.T) {
	name, tags, corrections := taskArgs(
		[]string{"installing", "+client:a", "server", "+project;x"},
		[]string{"ticket::12"},
	)
	assert.Equal(t, "installing server", name)
	assert.Equal(t, []string{"ticket:12", "client:a", "project:x"}, tags)
	assert.Equal(t, []string{
		`corrected tag "ticket::12" to "ticket:12"`,
		`corrected tag "project;x" to "project:x"`,
	}, corrections)
}

func TestFormatDuration(t *testing.T) {
	// below a day it is Go's format, cut to whole seconds
	for _, d := range []time.Duration{
		time.Second, 59 * time.Second, time.Minute, 65*time.Minute + 30*time.Second,
		time.Hour, 23*time.Hour + 59*time.Minute + 59*time.Second, -5 * time.Minute,
	} {
		assert.Equal(t, d.String(), formatDuration(d))
	}
	day := 24 * time.Hour
	for _, tc := range []struct {
		d    time.Duration
		want string
	}{
		{0, "0s"},
		{999 * time.Millisecond, "0s"},
		{90*time.Second + 500*time.Millisecond, "1m30s"},
		{day, "1d0h0m0s"},
		{day + 2*time.Hour + 5*time.Second, "1d2h0m5s"},
		{7*day - time.Second, "6d23h59m59s"},
		{7 * day, "1w0d0h0m0s"},
		{17*day + 4*time.Hour + 5*time.Minute + 6*time.Second, "2w3d4h5m6s"},
		{-(day + 30*time.Minute), "-1d0h30m0s"},
		{-(7*day + time.Second), "-1w0d0h0m1s"},
		{365 * day, "52w1d0h0m0s"},
	} {
		assert.Equal(t, tc.want, formatDuration(tc.d), tc.d.String())
	}
}

func TestFormatClock(t *testing.T) {
	warsaw, err := time.LoadLocation("Europe/Warsaw")
	require.NoError(t, err)
	now := time.Date(2026, 12, 20, 0, 30, 0, 0, warsaw)
	assert.Equal(t, "00:10", formatClock(time.Date(2026, 12, 19, 23, 10, 0, 0, time.UTC), now),
		"same date in now's time zone")
	assert.Equal(t, "2026-12-19 23:50", formatClock(time.Date(2026, 12, 19, 22, 50, 0, 0, time.UTC), now))
}

// show as a status line: the template can tell whether anything is tracked
func TestShowStatusLine(t *testing.T) {
	tc := newTestCLI(t)
	const tpl = `{{with .Current}}{{.Name}} {{dur .Duration}}{{else}}idle{{with .Last}} (last: {{.Name}}){{end}}{{end}}`
	assert.Equal(t, "idle\n", tc.ok("show", "--template", tpl))
	tc.at("10:00").ok("start", "a")
	assert.Equal(t, "a 20m0s\n", tc.at("10:20").ok("show", "--template", tpl))
	tc.ok("stop")
	assert.Equal(t, "idle (last: a)\n", tc.at("11:00").ok("show", "--template", tpl))

	_, err := tc.run("show", "--template", "{{.Current.Name}}")
	assert.ErrorContains(t, err, "nil pointer", "use with to handle nothing being tracked")
}

// the examples in doc/cli.md#your-own-time-and-duration-formats
func TestShowOwnFormats(t *testing.T) {
	warsaw, err := time.LoadLocation("Europe/Warsaw")
	require.NoError(t, err)
	tc := newTestCLI(t)
	tc.now = time.Date(2026, 12, 20, 9, 5, 7, 0, warsaw)
	tc.ok("start", "a")
	// sub-second now: durations are still whole seconds
	tc.now = time.Date(2026, 12, 20, 10, 10, 37, 500_000_000, warsaw)
	for tpl, want := range map[string]string{
		`{{.Start.Format "15:04"}}`:                           "09:05",
		`{{.Start.Format "Mon 2 Jan 15:04:05"}}`:              "Sun 20 Dec 09:05:07",
		`{{.Start.Format "2006-01-02T15:04:05Z07:00"}}`:       "2026-12-20T09:05:07+01:00",
		`{{.Start.UTC.Format "15:04"}}`:                       "08:05",
		`{{.Start.Unix}}`:                                     "1797753907",
		`{{dur .Duration}}`:                                   "1h5m30s",
		`{{.Duration}}`:                                       "1h5m30s",
		`{{printf "%.2f" .Duration.Hours}}`:                   "1.09",
		`{{printf "%.0f" (.Duration.Truncate 60e9).Minutes}}`: "65",
		`{{.Duration.Round 60e9}}`:                            "1h6m0s",
		`{{dur (.Duration.Truncate 60e9)}}`:                   "1h5m0s",
		`{{.Duration.Seconds}}`:                               "3930",
		`{{printf "%02d:%02d" (int .Duration.Hours) (mod (int .Duration.Minutes) 60)}}`: "01:05",
		`{{printf "%.2f" (mul .Duration.Hours 80)}}`:                                    "87.33",
		`{{dur (mul .Duration 2)}}`:                                                     "2h11m0s",
	} {
		assert.Equal(t, want+"\n", tc.ok("show", "--template", "{{with .Current}}"+tpl+"{{end}}"), tpl)
	}
}

func TestShowTemplateArithmeticErrors(t *testing.T) {
	tc := newTestCLI(t)
	tc.ok("start", "a")
	_, err := tc.run("show", "--template", "{{with .Current}}{{mod .Duration.Minutes 60}}{{end}}")
	assert.ErrorContains(t, err, "mod needs integers, convert with int first")
	_, err = tc.run("show", "--template", "{{with .Current}}{{add .Name 1}}{{end}}")
	assert.ErrorContains(t, err, `add: a (string) is not a number`)
}
