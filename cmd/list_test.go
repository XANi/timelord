package cmd

import (
	"testing"
	"time"

	"github.com/XANi/timelord/db"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPeriodBounds(t *testing.T) {
	// Sunday
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	days := db.Days{Location: time.UTC}
	ymd := func(t time.Time) string { return t.Format("2006-01-02 15:04") }
	for _, c := range []struct {
		period    string
		weekStart time.Weekday
		from, to  string
	}{
		{":today", time.Monday, "2026-12-20 00:00", "2026-12-21 00:00"},
		{":yesterday", time.Monday, "2026-12-19 00:00", "2026-12-20 00:00"},
		{":week", time.Monday, "2026-12-14 00:00", "2026-12-21 00:00"},
		{":WEEK", time.Monday, "2026-12-14 00:00", "2026-12-21 00:00"},
		{":week", time.Sunday, "2026-12-20 00:00", "2026-12-27 00:00"},
		{":week", time.Saturday, "2026-12-19 00:00", "2026-12-26 00:00"},
		{":last-week", time.Monday, "2026-12-07 00:00", "2026-12-14 00:00"},
		{":month", time.Monday, "2026-12-01 00:00", "2027-01-01 00:00"},
		{":last-month", time.Monday, "2026-11-01 00:00", "2026-12-01 00:00"},
	} {
		from, to, err := periodBounds(c.period, now, days, c.weekStart)
		require.NoError(t, err, c.period)
		assert.Equal(t, c.from+" "+c.to, ymd(from)+" "+ymd(to), "%s from %s", c.period, c.weekStart)
	}

	// January: last month is in the previous year; with day_end 06:00 at
	// 05:00 it is still the last day of December
	jan := time.Date(2027, 1, 1, 5, 0, 0, 0, time.UTC)
	late := db.Days{Location: time.UTC, End: db.TimeOfDay{Hour: 6}}
	from, to, err := periodBounds(":month", jan, late, time.Monday)
	require.NoError(t, err)
	assert.Equal(t, "2026-12-01 06:00 2027-01-01 06:00", ymd(from)+" "+ymd(to))
	from, to, err = periodBounds(":last-month", jan.Add(2*time.Hour), late, time.Monday)
	require.NoError(t, err)
	assert.Equal(t, "2026-12-01 06:00 2027-01-01 06:00", ymd(from)+" "+ymd(to))

	_, _, err = periodBounds(":fortnight", now, days, time.Monday)
	assert.EqualError(t, err, `unknown period ":fortnight"; use one of :today, :yesterday, :week, :last-week, :month, :last-month`)
}

func TestList(t *testing.T) {
	tc := newTestCLI(t)
	// Sunday 2026-12-20 10:00
	tc.ok("start", "--from", "2026-12-10 09:00", "--to", "2026-12-10 10:00", "old")
	tc.ok("start", "--from", "2026-12-14 09:00", "--to", "2026-12-14 10:30", "install", "+client:a")
	tc.ok("start", "--from", "2026-12-18 23:00", "--to", "2026-12-19 01:00", "night")
	tc.ok("start", "--from", "2026-12-19 09:00", "--to", "2026-12-19 10:00", "install", "+client:a")
	tc.at("09:00").ok("start", "call", "+client:b")
	tc.withDB(func(d *db.DB) {
		last, err := d.LastTimeEntry()
		require.NoError(t, err)
		_, err = d.SetTimeEntryAnnotation(last.ID, "about the server")
		require.NoError(t, err)
	})

	week := "2026-12-14 Mon  1h30m0s\n" +
		"@2-1  09:00-10:30             1h30m0s  install [client:a]\n" +
		"\n" +
		"2026-12-18 Fri  2h0m0s\n" +
		"@3-1  23:00-2026-12-19 01:00  2h0m0s   night\n" +
		"\n" +
		"2026-12-19 Sat  1h0m0s\n" +
		"@2-2  09:00-10:00             1h0m0s   install [client:a]\n" +
		"\n" +
		"2026-12-20 Sun  1h30m0s\n" +
		"@4-1  09:00-now               1h30m0s  call [client:b]: about the server\n" +
		"\n" +
		"total 6h0m0s\n"
	assert.Equal(t, week, tc.at("10:30").ok("list"), "this week by default")
	assert.Equal(t, week, tc.ok("list", ":week"))
	assert.Equal(t,
		"2026-12-10 Thu  1h0m0s\n"+
			"@1-1  09:00-10:00  1h0m0s  old\n",
		tc.ok("list", ":last-week"), "one day: no total")
	assert.Equal(t,
		"2026-12-19 Sat  1h0m0s\n"+
			"@2-2  09:00-10:00  1h0m0s  install [client:a]\n",
		tc.ok("list", "--from", "2026-12-19 02:00", "--to", "yesterday"))
	assert.Equal(t, "no time entries from 2026-12-21 to 2026-12-27\n",
		tc.ok("list", "--from", "2026-12-21", "--to", "2026-12-27"))

	// with day_end 06:00 the night belongs to Friday, and weeks start on Sunday
	tc.writeConfig("day_end: \"06:00\"\nweek_start: Sun\n")
	assert.Equal(t,
		"2026-12-20 Sun  1h30m0s\n"+
			"@4-1  09:00-now  1h30m0s  call [client:b]: about the server\n",
		tc.ok("list"))
	assert.Equal(t,
		"2026-12-18 Fri  2h0m0s\n"+
			"@3-1  23:00-01:00  2h0m0s  night\n",
		tc.ok("list", "--from", "2026-12-18", "--to", "2026-12-18"))

	for _, c := range []struct {
		args []string
		err  string
	}{
		{[]string{":week", ":month"}, `list takes one period, got ":week :month"`},
		{[]string{":week", "--from", "today"}, ":week cannot be used with --from or --to"},
		{[]string{"week"}, `unknown period "week"`},
		{[]string{"--from", "today", "--to", "yesterday"}, "--to must be later than --from"},
		{[]string{"--from", "soon"}, `--from: invalid time "soon"`},
	} {
		_, err := tc.run(append([]string{"list"}, c.args...)...)
		assert.ErrorContains(t, err, c.err, "%v", c.args)
	}
	tc.writeConfig("week_start: someday\n")
	_, err := tc.run("list")
	assert.ErrorContains(t, err, `invalid day "someday", expected a day of the week such as monday`)
}

func TestListLeavesOutDeletedTasks(t *testing.T) {
	tc := newTestCLI(t)
	tc.ok("start", "--from", "09:00", "--to", "09:30", "kept")
	tc.ok("start", "--from", "09:30", "--to", "10:00", "dropped")
	assert.Equal(t, "deleted task \"dropped\" @2\n", tc.ok("delete", "@2"))
	assert.Equal(t,
		"2026-12-20 Sun  30m0s\n"+
			"@1-1  09:00-09:30  30m0s  kept\n",
		tc.ok("list", ":today"))
}

func TestStartAlias(t *testing.T) {
	tc := newTestCLI(t)
	tc.at("09:00").ok("start", "install", "+client:a")
	tc.at("09:30").ok("start", "call")
	assert.Equal(t,
		"stopped \"call\" after 30m0s @2-1\n"+
			"started \"install\" [client:a] @1-2\n",
		tc.at("10:00").ok("start", "@1"))
	assert.Equal(t,
		"stopped \"install\" [client:a] after 30m0s @1-2\n"+
			"added 30m0s to \"call\", 08:00 to 08:30 @2-2\n",
		tc.at("10:30").ok("stop")+tc.ok("start", "--from", "08:00", "--to", "08:30", "@2"))

	// a done task's alias works like its name and tags
	tc.withDB(func(d *db.DB) {
		task, _, err := d.ResolveAlias(db.Alias{Task: 1}, tc.now)
		require.NoError(t, err)
		_, err = d.SetTaskStatus(task.ID, db.StatusDone, false)
		require.NoError(t, err)
	})
	assert.Equal(t,
		"\"install\" is done, started a new task\n"+
			"started \"install\" [client:a] @3-1\n",
		tc.ok("start", "@1"))

	for _, c := range []struct {
		args []string
		err  string
	}{
		{[]string{"@9"}, "unknown alias @9; list shows the aliases of time entries and their tasks"},
		{[]string{"@1-1"}, "@1-1 is a time entry; start takes the alias of a task, @1"},
		{[]string{"@1", "+x"}, "the alias @1 stands for a task's name and tags, so it cannot be combined with others"},
		{[]string{"fix", "@1"}, "cannot be combined"},
		{[]string{"@1", "-t", "x"}, "cannot be combined"},
	} {
		_, err := tc.run(append([]string{"start"}, c.args...)...)
		assert.ErrorContains(t, err, c.err, "%v", c.args)
	}
	assert.Equal(t,
		"stopped \"install\" [client:a] after 0s @3-1\n"+
			"started new task \"email @work\" @4-1\n",
		tc.ok("start", "email", "@work"), "not an alias")
}

func TestDelete(t *testing.T) {
	tc := newTestCLI(t)
	tc.ok("start", "--from", "08:00", "--to", "08:30", "a")
	tc.ok("start", "--from", "08:30", "--to", "09:00", "a")
	tc.at("09:00").ok("start", "b", "+x")
	tc.at("09:30")

	for _, c := range []struct {
		args []string
		err  string
	}{
		{nil, "give the alias of a time entry (@3-2) or a task (@3), as shown by list"},
		{[]string{"a"}, `"a" is not an alias; they look like @3-2 (a time entry) or @3 (a task)`},
		{[]string{"@1-1", "@1-9"}, "unknown alias @1-9"},
	} {
		_, err := tc.run(append([]string{"delete"}, c.args...)...)
		assert.ErrorContains(t, err, c.err, "%v", c.args)
	}
	assert.Contains(t, tc.ok("list", ":today"), "@1-1", "an error deletes nothing")

	assert.Equal(t,
		"deleted time entry of \"a\", 08:00 to 08:30 @1-1\n"+
			"deleted time entry of \"b\" [x], 09:00 still running @2-1\n",
		tc.ok("delete", "@1-1", "@2-1", "@1-1"))
	assert.Equal(t, "2026-12-20 Sun  30m0s\n@1-2  08:30-09:00  30m0s  a\n", tc.ok("list", ":today"))
	assert.Equal(t, "nothing is running\n", tc.ok("stop"))
	_, err := tc.run("delete", "@1-1")
	assert.EqualError(t, err, "time entry of \"a\" is already deleted @1-1")

	assert.Equal(t, "deleted task \"a\" @1\n", tc.ok("delete", "@1"))
	_, err = tc.run("delete", "@1-2")
	assert.NoError(t, err, "a deleted task's time entries can still be deleted")
	_, err = tc.run("delete", "@1")
	assert.EqualError(t, err, "task \"a\" is already deleted @1")
	assert.Equal(t, "no time entries from 2026-12-20\n", tc.ok("list", ":today"))
}

func TestShowAliases(t *testing.T) {
	tc := newTestCLI(t)
	tc.at("09:00").ok("start", "a")
	assert.Equal(t, "@1 @1-1\n", tc.ok("show", "--template", `{{with .Current}}{{.Alias}} {{.EntryAlias}}{{end}}`))
	tc.ok("start", "b")
	assert.Equal(t, "@2-1\n", tc.ok("show", "--template", `{{.Last.EntryAlias}}`))
}
