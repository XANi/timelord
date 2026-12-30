package report

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/XANi/timelord/db"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func dec(day int, clock string) time.Time {
	t, err := time.Parse("2006-01-02 15:04", "2026-12-01 "+clock)
	if err != nil {
		panic(err)
	}
	return t.AddDate(0, 0, day-1)
}

var utc = db.Days{Location: time.UTC}

// fixture fills a database with a week of time entries, 2026-12-01 to
// 2026-12-07, and a time entry still running at 2026-12-07 12:00.
func fixture(t *testing.T) *db.DB {
	d, err := db.New(db.Config{Path: filepath.Join(t.TempDir(), "t.sqlite3")})
	require.NoError(t, err)
	t.Cleanup(func() { _ = d.Close() })
	add := func(name string, tags []string, start, end time.Time) {
		_, _, err := d.AddTimeEntry(name, tags, start, end, utc)
		require.NoError(t, err)
	}
	install := []string{"Client:A", "ticket:1"}
	add("install", install, dec(0, "23:00"), dec(1, "01:00")) // starts before the report
	add("install", install, dec(1, "09:00"), dec(1, "12:00"))
	add("install", install, dec(2, "22:00"), dec(3, "02:00")) // crosses midnight
	add("maintenance", []string{"client:a"}, dec(1, "11:00"), dec(1, "12:00"))
	add("shared", []string{"client:a", "client:b"}, dec(4, "10:00"), dec(4, "11:00"))
	add("old", []string{"client:b"}, dec(3, "10:00"), dec(3, "10:45"))
	add("lawn", nil, dec(5, "10:00"), dec(5, "11:30"))
	add("other", []string{"client:c"}, dec(6, "10:00"), dec(6, "11:00"))
	add("other", []string{"client:c"}, dec(6, "10:30"), dec(6, "11:30")) // overlaps its own time entry
	add("outside", nil, dec(9, "10:00"), dec(9, "11:00"))
	tasks, err := d.ListTasks(db.TaskFilter{})
	require.NoError(t, err)
	for _, task := range tasks {
		if task.Name == "old" {
			_, err := d.DeleteTask(task.ID)
			require.NoError(t, err)
		}
	}
	_, _, err = d.Start("current", []string{"client:a"}, dec(7, "10:00"))
	require.NoError(t, err)
	return d
}

func week(q Query) Query {
	q.From, q.To, q.Now = dec(1, "00:00"), dec(8, "00:00"), dec(7, "12:00")
	if q.Days.Location == nil {
		q.Days = utc
	}
	return q
}

func taskNames(tasks []*Task) []string {
	var out []string
	for _, t := range tasks {
		out = append(out, t.Info.Name)
	}
	return out
}

func task(t *testing.T, r *Report, name string) *Task {
	for _, task := range r.Tasks {
		if task.Info.Name == name {
			return task
		}
	}
	t.Fatalf("no task %q in the report", name)
	return nil
}

func TestBuild(t *testing.T) {
	d := fixture(t)
	r, err := Build(d, week(Query{}))
	require.NoError(t, err)

	assert.Len(t, r.Days, 7)
	assert.Equal(t, "2026-12-01", r.Days[0].String())
	assert.Equal(t, []string{"current", "install", "lawn", "maintenance", "old", "other", "shared"}, taskNames(r.Tasks))
	assert.True(t, r.HasDeleted())

	install := task(t, r, "install")
	assert.Equal(t, 8*time.Hour, install.Time, "1h cut at the start + 3h + 4h")
	assert.Equal(t, map[db.Date]time.Duration{
		{Year: 2026, Month: 12, Day: 1}: 4 * time.Hour,
		{Year: 2026, Month: 12, Day: 2}: 2 * time.Hour,
		{Year: 2026, Month: 12, Day: 3}: 2 * time.Hour,
	}, install.ByDay)
	require.Len(t, install.Entries, 3)
	assert.True(t, install.Entries[0].Cut)
	assert.Equal(t, dec(1, "00:00"), install.Entries[0].Start)
	assert.False(t, install.Entries[1].Cut)
	assert.False(t, install.Overlap, "overlapping another task does not count")
	assert.Zero(t, install.Entries[1].Overlap)
	assert.False(t, task(t, r, "maintenance").Overlap)

	other := task(t, r, "other")
	assert.True(t, other.Overlap)
	assert.Equal(t, 30*time.Minute, other.Entries[0].Overlap)
	assert.Equal(t, 30*time.Minute, other.Entries[1].Overlap)
	assert.Equal(t, 90*time.Minute, other.Time, "the overlap counted once")

	old := task(t, r, "old")
	assert.Equal(t, Times{Deleted: 45 * time.Minute}, old.Times)

	current := task(t, r, "current")
	assert.Equal(t, 2*time.Hour, current.Time, "running until now")
	assert.True(t, current.Entries[0].Running)
	assert.False(t, current.Entries[0].Cut)

	// install 8h + maintenance inside it + shared 1h + current 2h + lawn 1.5h + other 1.5h
	assert.Equal(t, Times{Time: 14 * time.Hour, Deleted: 45 * time.Minute}, r.Root.Times)
	assert.Nil(t, r.Root.Groups)
	assert.Len(t, r.Root.Tasks, 7)
	assert.Equal(t, Times{Time: 4 * time.Hour}, r.ByDay[db.Date{Year: 2026, Month: 12, Day: 1}], "overlap counted once")
	assert.Equal(t, Times{Time: 2 * time.Hour, Deleted: 45 * time.Minute}, r.ByDay[db.Date{Year: 2026, Month: 12, Day: 3}])
	assert.Len(t, r.Entries, 10)
}

func TestBuildGroups(t *testing.T) {
	d := fixture(t)
	r, err := Build(d, week(Query{GroupBy: []string{"Client", "ticket:"}}))
	require.NoError(t, err)
	var names []string
	for _, g := range r.Root.Groups {
		names = append(names, g.Name())
	}
	assert.Equal(t, []string{"Client:A", "client:b", "client:c", "(no client)"}, names, "stored spelling of the first task found")

	a := r.Root.Groups[0]
	assert.Equal(t, Times{Time: 11 * time.Hour}, a.Times, "install 8h, maintenance inside it, shared 1h, current 2h")
	require.Len(t, a.Groups, 2)
	assert.Equal(t, "ticket:1", a.Groups[0].Name())
	assert.Equal(t, []string{"install"}, taskNames(a.Groups[0].Tasks))
	assert.Equal(t, "(no ticket)", a.Groups[1].Name())
	assert.Equal(t, []string{"current", "maintenance", "shared"}, taskNames(a.Groups[1].Tasks))

	b := r.Root.Groups[1]
	assert.Equal(t, Times{Time: time.Hour, Deleted: 45 * time.Minute}, b.Times)
	assert.Equal(t, []string{"old", "shared"}, taskNames(b.Groups[0].Tasks))
	assert.Equal(t, 14*time.Hour, r.Root.Time, "shared is in two groups but counts once")

	_, err = Build(d, week(Query{GroupBy: []string{"client:a"}}))
	assert.ErrorContains(t, err, `invalid group prefix "client:a"`)
}

func TestBuildTagFilters(t *testing.T) {
	d := fixture(t)
	for _, tc := range []struct {
		include, exclude []string
		want             []string
	}{
		{[]string{"client:*"}, nil, []string{"current", "install", "maintenance", "old", "other", "shared"}},
		{[]string{"client:*"}, []string{"client:c", "ticket:*"}, []string{"current", "maintenance", "old", "shared"}},
		{[]string{"CLIENT: B"}, nil, []string{"old", "shared"}},
		{[]string{"client:b"}, []string{"client:a"}, []string{"old"}},
		{nil, []string{"client:*"}, []string{"lawn"}},
		{[]string{"nothing"}, nil, nil},
	} {
		r, err := Build(d, week(Query{Include: tc.include, Exclude: tc.exclude}))
		require.NoError(t, err)
		assert.Equal(t, tc.want, taskNames(r.Tasks), "include %v exclude %v", tc.include, tc.exclude)
	}
	_, err := Build(d, week(Query{Include: []string{":a"}}))
	assert.ErrorContains(t, err, "empty prefix")
}

func TestBuildDayEnd(t *testing.T) {
	d := fixture(t)
	days := db.Days{Location: time.UTC, End: db.TimeOfDay{Hour: 6}}
	q := week(Query{Days: days})
	q.From, q.To = days.Start(db.Date{Year: 2026, Month: 12, Day: 1}), days.Start(db.Date{Year: 2026, Month: 12, Day: 8})
	r, err := Build(d, q)
	require.NoError(t, err)
	install := task(t, r, "install")
	assert.Equal(t, 7*time.Hour, install.Time, "the hour before 06:00 on 12-01 belongs to 11-30")
	assert.Equal(t, map[db.Date]time.Duration{
		{Year: 2026, Month: 12, Day: 1}: 3 * time.Hour,
		{Year: 2026, Month: 12, Day: 2}: 4 * time.Hour,
	}, install.ByDay, "the night counts for the day it started")
}

func TestBuildBounds(t *testing.T) {
	d := fixture(t)
	q := week(Query{})
	q.To = q.From
	_, err := Build(d, q)
	assert.ErrorContains(t, err, "must be later than its start")

	// a report ending before now cuts the running time entry
	q = week(Query{})
	q.From, q.To, q.Now = dec(7, "00:00"), dec(7, "11:00"), dec(7, "12:00")
	r, err := Build(d, q)
	require.NoError(t, err)
	current := task(t, r, "current")
	assert.Equal(t, time.Hour, current.Time)
	assert.True(t, current.Entries[0].Cut)
	assert.Equal(t, []db.Date{{Year: 2026, Month: 12, Day: 7}}, r.Days)
}

func dayNames(r *Report) []string {
	var out []string
	for _, d := range r.Daily {
		out = append(out, d.Date.String())
	}
	return out
}

func TestBuildDaily(t *testing.T) {
	d := fixture(t)
	q := week(Query{GroupBy: []string{"client"}})
	q.To = dec(9, "00:00") // 12-08 has no time
	r, err := Build(d, q)
	require.NoError(t, err)
	assert.Len(t, r.Days, 8)
	assert.Equal(t, []string{"2026-12-01", "2026-12-02", "2026-12-03", "2026-12-04", "2026-12-05", "2026-12-06", "2026-12-07"},
		dayNames(r), "only days with time")

	first := r.Daily[0]
	assert.Equal(t, Times{Time: 4 * time.Hour}, first.Root.Times)
	require.Len(t, first.Root.Groups, 1)
	assert.Equal(t, "Client:A", first.Root.Groups[0].Name())
	assert.Equal(t, []string{"install", "maintenance"}, taskNames(first.Root.Groups[0].Tasks))
	install := first.Root.Groups[0].Tasks[0]
	assert.Equal(t, 4*time.Hour, install.Time, "that day's time only")
	assert.Same(t, task(t, r, "install").Info, install.Info)

	third := r.Daily[2]
	assert.Equal(t, Times{Time: 2 * time.Hour, Deleted: 45 * time.Minute}, third.Root.Times)
	night := third.Root.Groups[0].Tasks[0]
	require.Len(t, night.Entries, 1)
	assert.Equal(t, dec(3, "00:00"), night.Entries[0].Start, "the part after midnight")
	assert.True(t, night.Entries[0].Cut)
	assert.Equal(t, 4*time.Hour, task(t, r, "install").Entries[2].Duration(), "the report's own entries are not changed")

	sixth := r.Daily[5]
	assert.True(t, sixth.Root.Groups[0].Tasks[0].Overlap)

	days := db.Days{Location: time.UTC, End: db.TimeOfDay{Hour: 6}}
	q = week(Query{Days: days})
	q.From, q.To = days.Start(db.Date{Year: 2026, Month: 12, Day: 2}), days.Start(db.Date{Year: 2026, Month: 12, Day: 4})
	r, err = Build(d, q)
	require.NoError(t, err)
	assert.Equal(t, []string{"2026-12-02", "2026-12-03"}, dayNames(r))
	assert.Equal(t, 4*time.Hour, r.Daily[0].Root.Time, "with day_end 06:00 the whole night is on 12-02")
	assert.False(t, r.Daily[0].Root.Tasks[0].Entries[0].Cut)
	assert.Equal(t, Times{Deleted: 45 * time.Minute}, r.Daily[1].Root.Times)
}
