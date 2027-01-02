package cmd

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/XANi/timelord/db"
	"github.com/XANi/timelord/report/xlsx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xuri/excelize/v2"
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
			"started new task \"installing server\" [client:a] @1-1\n",
		tc.at("10:00").ok("start", "installing", "server", "+client:a"))
	assert.Equal(t,
		"installing server [client:a] @1-1\n"+
			"started 10:00, running, total 1h30m0s, current 1h30m0s\n",
		tc.at("11:30").ok("show"))

	// flags may follow the name; different spelling uses the existing task
	assert.Equal(t,
		"using existing task \"installing server\" [client:a]\n"+
			"stopped \"installing server\" [client:a] after 2h0m0s @1-1\n"+
			"started \"installing server\" [client:a] @1-2\n",
		tc.at("12:00").ok("start", "Installing", "-t", "Client: A", "Server"))
	assert.Equal(t,
		"stopped \"installing server\" [client:a] after 30m0s @1-2\n"+
			"started new task \"other\" @2-1\n",
		tc.at("12:30").ok("start", "other"))

	assert.Equal(t, "stopped \"other\" after 30m0s @2-1\n", tc.at("13:00").ok("stop"))
	assert.Equal(t, "nothing is running\n", tc.ok("stop"))
	assert.Equal(t,
		"no task is being tracked\n"+
			"last: other @2-1\n"+
			"started 12:30, stopped 13:00, total 30m0s, current 30m0s\n",
		tc.at("14:00").ok("show"))

	assert.Equal(t, "started \"other\" @2-2\n", tc.ok("continue"))
	assert.Equal(t, "\"other\" is already running @2-2\n", tc.ok("continue"))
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
			"started \"other\" @3-1\n",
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
			"stopped \"other task\" after 1h20m0s @2-1\n"+
			"started \"TaskA\" [project:A] @1-2\n",
		tc.at("11:20").ok("start", "taska", "+project;a"))

	_, err := tc.run("start", "x", "+:a")
	assert.ErrorContains(t, err, `invalid tag ":a": empty prefix`)
	tc.ok("stop")
	assert.Equal(t,
		"new tag \"note:a,b\"\n"+
			"started new task \"x\" [note:a,b] @3-1\n",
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
		"night @1-1\n"+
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

func TestStartFromTo(t *testing.T) {
	tc := newTestCLI(t)
	tc.at("09:00").ok("start", "current", "+a")
	current := `{{with .Current}}{{.Name}} {{clock .Start}}{{else}}idle{{end}}`

	// a finished time entry leaves the running one alone
	assert.Equal(t,
		"new tag \"b\"\n"+
			"added 1h0m0s to new task \"past\" [b], 10:00 to 11:00 @2-1\n"+
			"overlaps time entry of \"current\" [a], 09:00 still running @1-1\n",
		tc.at("12:00").ok("start", "--from", "10:00", "--to", "11:00", "past", "+b"))
	assert.Equal(t, "current 09:00\n", tc.ok("show", "--template", current))
	assert.Equal(t,
		"added 1h0m0s to \"past\" [b], 10:30 to 11:30 @2-2\n"+
			"overlaps time entry of \"current\" [a], 09:00 still running @1-1\n"+
			"overlaps time entry of \"past\" [b], 10:00 to 11:00 @2-1\n",
		tc.ok("start", "past", "+b", "--from", "1h30m ago", "--to", "30m ago"))
	assert.Equal(t,
		"added 2h0m0s to new task \"night\", 2026-12-19 23:00 to 01:00 @3-1\n",
		tc.ok("start", "--from", "yesterday 23:00", "--to", "2026-12-20 01:00", "night"))

	// --from alone starts in the past and stops the running one then
	assert.Equal(t,
		"stopped \"current\" [a] after 2h45m0s @1-1\n"+
			"started new task \"next\" at 11:45 @4-1\n",
		tc.ok("start", "--from", "11:45", "next"))
	assert.Equal(t, "next 11:45\n", tc.ok("show", "--template", current))
	// a running time entry that started later is stopped at its own start
	assert.Equal(t,
		"stopped \"next\" after 0s @4-1\n"+
			"started new task \"again\" at 11:30 @5-1\n"+
			"overlaps time entry of \"current\" [a], 09:00 to 11:45 @1-1\n",
		tc.ok("start", "--from", "30m ago", "again"))
	assert.Equal(t,
		"stopped \"again\" after 1h0m0s @5-1\n"+
			"started \"again\" @5-2\n",
		tc.at("12:30").ok("start", "--from", "now", "again"), "from now is a plain start")

	for _, c := range []struct {
		args []string
		err  string
	}{
		{[]string{"--to", "11:00"}, "--to needs --from"},
		{[]string{"--from", "13:00"}, `--from "13:00" is in the future; for yesterday write "yesterday 13:00"`},
		{[]string{"--from", "2026-12-21 10:00"}, `--from "2026-12-21 10:00" is in the future`},
		{[]string{"--from", "11:00", "--to", "13:00"}, `--to "13:00" is in the future`},
		{[]string{"--from", "2h ago", "--to", "3h ago"}, "--to (09:30) must be later than --from (10:30)"},
		{[]string{"--from", "2h ago", "--to", "2h ago"}, "must be later than --from"},
		{[]string{"--from", "tomorrow"}, `--from: invalid time "tomorrow"`},
	} {
		_, err := tc.run(append([]string{"start"}, append(c.args, "x")...)...)
		assert.ErrorContains(t, err, c.err, "%v", c.args)
	}
	assert.Equal(t, "again 12:30\n", tc.ok("show", "--template", current), "errors change nothing")
}

func TestStartToDoneTask(t *testing.T) {
	tc := newTestCLI(t)
	// far ahead, so tasks created while the test runs are older than their
	// time entries
	tc.now = time.Date(2099, 6, 10, 10, 0, 0, 0, time.UTC)
	tc.writeConfig("day_end: \"06:00\"\n")
	done := func(name string) {
		tc.ok("start", "--from", "yesterday 08:00", "--to", "yesterday 09:00", name, "+client:a")
		tc.withDB(func(d *db.DB) {
			tasks, err := d.ListTasks(db.TaskFilter{})
			require.NoError(t, err)
			for _, task := range tasks {
				if task.Name == name {
					_, err = d.SetTaskStatus(task.ID, db.StatusDone, false)
					require.NoError(t, err)
				}
			}
		})
	}

	done("report")
	assert.Equal(t,
		"added 1h0m0s to done task \"report\" [client:a], 03:00 to 04:00 @1-2\n",
		tc.ok("start", "--from", "03:00", "--to", "04:00", "report", "+client:a"),
		"before the day end, so the same day as the done task's time")

	done("audit")
	out := tc.ok("start", "--from", "07:00", "--to", "08:00", "audit", "+client:a")
	assert.Regexp(t,
		`^"audit" is done \(\d{4}-\d\d-\d\d to 2099-06-09\), added the time entry to a new task
added 1h0m0s to "audit" \[client:a\], 07:00 to 08:00 @3-1
$`, out)

	tc.writeConfig("day_end: 6am\n")
	_, err := tc.run("start", "--from", "07:00", "--to", "08:00", "audit", "+client:a")
	assert.ErrorContains(t, err, `day_end in `)
	assert.ErrorContains(t, err, `invalid time of day "6am", expected HH:MM`)
}

func TestStopInThePast(t *testing.T) {
	tc := newTestCLI(t)
	current := `{{with .Current}}{{.Name}} {{clock .Start}}{{else}}idle, last {{.Last.Name}} {{clock .Last.Start}} to {{clock .Last.End}}{{end}}`

	tc.at("09:00").ok("start", "forgotten")
	for _, c := range []struct {
		args []string
		err  string
	}{
		{[]string{"--to", "11:00", "--after", "1h"}, "--to and --after cannot be used together"},
		{[]string{"--to", "08:30"}, "--to (08:30) is before the running time entry started (09:00)"},
		{[]string{"--to", "13:00"}, `--to "13:00" is in the future; for yesterday write "yesterday 13:00"`},
		{[]string{"--after", "4h"}, "--after 4h0m0s is in the future: the time entry started at 09:00 and has run for 3h0m0s"},
		{[]string{"--after", "0"}, `--after "0" must be longer than 0s`},
		{[]string{"--after", "-1h"}, `--after "-1h" must be longer than 0s`},
		{[]string{"--after", "soon"}, "--after: invalid duration"},
		{[]string{"--to", "later"}, `--to: invalid time "later"`},
	} {
		_, err := tc.at("12:00").run(append([]string{"stop"}, c.args...)...)
		assert.ErrorContains(t, err, c.err, "%v", c.args)
	}
	assert.Equal(t, "forgotten 09:00\n", tc.ok("show", "--template", current), "errors change nothing")

	assert.Equal(t, "stopped \"forgotten\" after 1h30m0s, at 10:30 @1-1\n", tc.ok("stop", "--after", "1h30m"))
	assert.Equal(t, "idle, last forgotten 09:00 to 10:30\n", tc.ok("show", "--template", current))
	assert.Equal(t, "nothing is running\n", tc.ok("stop", "--after", "1h"))

	tc.ok("start", "--from", "yesterday 17:00", "overnight")
	assert.Equal(t, "stopped \"overnight\" after 1h15m0s, at 2026-12-19 18:15 @2-1\n",
		tc.ok("stop", "--to", "yesterday 18:15"))
	tc.at("11:00").ok("start", "again")
	assert.Equal(t, "stopped \"again\" after 1h0m0s, at 12:00 @3-1\n", tc.at("13:00").ok("stop", "--to", "1h ago"))
	tc.ok("start", "plain")
	assert.Equal(t, "stopped \"plain\" after 30m0s @4-1\n", tc.at("13:30").ok("stop"),
		"without options it stops now and does not say when")
}

func TestShowDayFormat(t *testing.T) {
	tc := newTestCLI(t)
	tc.at("10:00").ok("start", "--from", "yesterday 23:30", "x")
	tc.ok("stop", "--to", "00:15")
	tpl := `{{with .Last}}{{dayfmt .Start "15:04" "Mon 2 Jan 15:04"}} to {{dayfmt .End "15:04" "Mon 2 Jan 15:04"}}` +
		` {{isToday .Start}} {{isToday .End}}{{end}}`
	assert.Equal(t, "Sat 19 Dec 23:30 to 00:15 false true\n", tc.ok("show", "--template", tpl))
	assert.Equal(t, "no task is being tracked\nlast: x @1-1\nstarted 2026-12-19 23:30, stopped 00:15, total 45m0s, current 45m0s\n", tc.ok("show"))

	_, err := tc.run("show", "--template", `{{with .Last}}{{dayfmt .Start "15:04"}}{{end}}`)
	assert.ErrorContains(t, err, "wrong number of args for dayfmt")
}

func TestShowTaskStart(t *testing.T) {
	tc := newTestCLI(t)
	tc.at("09:00").ok("start", "--from", "yesterday 15:00", "x")
	assert.Equal(t, "x @1-1\nstarted 2026-12-19 15:00, running, total 18h0m0s, current 18h0m0s\n",
		tc.ok("show"), "the task's first time entry: no [first: ...]")
	tc.ok("stop", "--to", "yesterday 16:00")
	tc.at("10:00").ok("start", "x")
	assert.Equal(t, "x @1-2\nstarted 10:00 [first: 2026-12-19 15:00], running, total 1h30m0s, current 30m0s\n",
		tc.at("10:30").ok("show"))
	tc.ok("stop")
	assert.Equal(t, "no task is being tracked\nlast: x @1-2\nstarted 10:00 [first: 2026-12-19 15:00], stopped 10:30, total 1h30m0s, current 30m0s\n",
		tc.ok("show"))
	assert.Equal(t, "2026-12-19 15:00\n", tc.ok("show", "--template", `{{.Last.TaskStart.Format "2006-01-02 15:04"}}`))
}

func TestReport(t *testing.T) {
	tc := newTestCLI(t)
	tc.ok("start", "--from", "2026-12-01 09:00", "--to", "2026-12-01 11:00", "install", "+client:a")
	tc.ok("start", "--from", "2026-12-02 09:00", "--to", "2026-12-02 09:30", "call", "+client:b")
	tc.ok("start", "--from", "2026-11-30 09:00", "--to", "2026-11-30 10:00", "november", "+client:a")
	file := filepath.Join(t.TempDir(), "dec.xlsx")

	assert.Equal(t, "wrote "+file+": 2 tasks, 2h30m0s\n", tc.ok("report", "-o", file), "this month by default")
	f, err := excelize.OpenFile(file)
	require.NoError(t, err)
	v, err := f.GetCellValue(xlsx.SheetByDay, "B2")
	require.NoError(t, err)
	assert.Equal(t, "2026-12-01 to 2026-12-20", v)
	require.NoError(t, f.Close())

	assert.Equal(t, "wrote "+file+": 1 task, 2h0m0s\n", tc.ok("report", "-o", file, "-t", "client:*", "-x", "client:b"))
	assert.Equal(t, "wrote "+file+": 1 task, 1h0m0s\n", tc.ok("report", "-o", file, "--month", "2026-11"))
	assert.Equal(t, "wrote "+file+": 3 tasks, 3h30m0s\n", tc.ok("report", "-o", file, "--from", "2026-11-30", "--to", "yesterday"))
	assert.Equal(t, "wrote "+file+": 1 task, 1h0m0s\n", tc.ok("report", "-o", file, "--from", "2026-12-01 10:00", "--to", "2026-12-01"))
	assert.Equal(t, "wrote "+file+": 1 task, 1h0m0s\n", tc.ok("report", ":last-month", "-o", file))
	assert.Equal(t, "wrote "+file+": 2 tasks, 2h30m0s\n", tc.ok("report", "-o", file, ":month"))
	f, err = excelize.OpenFile(file)
	require.NoError(t, err)
	v, err = f.GetCellValue(xlsx.SheetByDay, "B2")
	require.NoError(t, err)
	assert.Equal(t, "2026-12-01 to 2026-12-31", v, "a period is reported whole")
	require.NoError(t, f.Close())
	tc.writeConfig("week_start: tuesday\n")
	assert.Equal(t, "wrote "+file+": 0 tasks, 0s\n", tc.ok("report", "-o", file, ":last-week"))
	f, err = excelize.OpenFile(file)
	require.NoError(t, err)
	v, err = f.GetCellValue(xlsx.SheetByDay, "B2")
	require.NoError(t, err)
	assert.Equal(t, "2026-12-08 to 2026-12-14", v, "Tuesday to Monday")
	require.NoError(t, f.Close())
	tc.writeConfig("week_start: monday\n")
	assert.Equal(t, "wrote "+file+": 2 tasks, 2h30m0s\n", tc.ok("report", "-o", file, "--group-by", "client,ticket"))
	f, err = excelize.OpenFile(file)
	require.NoError(t, err)
	rows, err := f.GetRows(xlsx.SheetByDay)
	require.NoError(t, err)
	var column []string
	for _, row := range rows {
		if len(row) > 0 {
			column = append(column, row[0])
		}
	}
	assert.Contains(t, column, "2026-12-01 Tue")
	assert.Contains(t, column, "2026-12-02 Wed")
	require.NoError(t, f.Close())

	for _, c := range []struct {
		args []string
		err  string
	}{
		{[]string{"-o", "x.csv"}, `cannot write "x.csv": only .xlsx reports exist so far`},
		{[]string{"-o", file, "--month", "2026-11", "--from", "2026-11-02"}, "--month cannot be used with --from or --to"},
		{[]string{"-o", file, ":month", "--month", "2026-11"}, ":month cannot be used with --month, --from or --to"},
		{[]string{"-o", file, ":month", "--from", "yesterday"}, ":month cannot be used with --month, --from or --to"},
		{[]string{"-o", file, ":month", ":week"}, `report takes one period, got ":month :week"`},
		{[]string{"-o", file, "month"}, `unknown period "month"`},
		{[]string{"-o", file, "--month", "November"}, `--month: invalid month "November", expected YYYY-MM`},
		{[]string{"-o", file, "--from", "2026-12-05", "--to", "2026-12-04"}, "--to (2026-12-05 00:00) must be later than --from (2026-12-05 00:00)"},
		{[]string{"-o", file, "--from", "someday"}, `--from: invalid time "someday"`},
		{[]string{"-o", file, "-t", ":a"}, "empty prefix"},
		{[]string{}, `"output" not set`},
	} {
		_, err := tc.run(append([]string{"report"}, c.args...)...)
		assert.ErrorContains(t, err, c.err, "%v", c.args)
	}
}

func TestReportBound(t *testing.T) {
	days := db.Days{Location: time.UTC, End: db.TimeOfDay{Hour: 6}}
	now := time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC) // still 12-19 with day_end 06:00
	for _, c := range []struct {
		in   string
		end  bool
		want string
	}{
		{"2026-12-05", false, "2026-12-05 06:00"},
		{"2026-12-05", true, "2026-12-06 06:00"},
		{"today", false, "2026-12-19 06:00"},
		{"yesterday", true, "2026-12-19 06:00"},
		{"2026-12-05 10:15", true, "2026-12-05 10:15"},
		{"2h ago", false, "2026-12-20 01:00"},
	} {
		got, err := reportBound(c.in, now, days, c.end)
		require.NoError(t, err)
		assert.Equal(t, c.want, got.Format("2006-01-02 15:04"), "%s end=%v", c.in, c.end)
	}
}

func TestShowIsTheDefault(t *testing.T) {
	tc := newTestCLI(t)
	assert.Equal(t, "no task is being tracked\n", tc.ok())
	tc.at("09:00").ok("start", "a")
	tc.at("10:00")
	assert.Equal(t, tc.ok("show"), tc.ok())
	assert.Equal(t, "a @1-1\nstarted 09:00, running, total 1h0m0s, current 1h0m0s\n", tc.ok("-d"), "global options before no command")
	tc.writeConfig("show_template: '{{.Current.Name}}'\n")
	assert.Equal(t, "a\n", tc.ok(), "show_template applies")
	_, err := tc.run("stat")
	assert.EqualError(t, err, `unknown command "stat", see timelord --help`)
}
