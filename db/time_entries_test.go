package db

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func entryIDs(entries []TimeEntry) []string {
	var out []string
	for _, e := range entries {
		out = append(out, e.ID)
	}
	return out
}

func TestTimeEntries(t *testing.T) {
	d, _ := newTestDB(t)
	_, s1, err := d.Start("a", nil, hours(0))
	require.NoError(t, err)
	_, err = d.StopRunning(hours(1))
	require.NoError(t, err)
	_, s2, err := d.Start("b", nil, hours(2))
	require.NoError(t, err)
	_, err = d.StopRunning(hours(3))
	require.NoError(t, err)
	_, s3, err := d.Start("a", nil, hours(4))
	require.NoError(t, err)
	e1, e2, e3 := s1.Entry.ID, s2.Entry.ID, s3.Entry.ID

	for _, tc := range []struct {
		name string
		f    TimeEntryFilter
		want []string
	}{
		{"all", TimeEntryFilter{}, []string{e1, e2, e3}},
		{"overlapping range", TimeEntryFilter{From: hours(0.5), To: hours(2.5)}, []string{e1, e2}},
		{"end is exclusive", TimeEntryFilter{From: hours(1), To: hours(2)}, nil},
		{"running extends to infinity", TimeEntryFilter{From: hours(100)}, []string{e3}},
		{"per task", TimeEntryFilter{TaskID: s1.Task.ID}, []string{e1, e3}},
	} {
		got, err := d.ListTimeEntries(tc.f)
		require.NoError(t, err)
		assert.Equal(t, tc.want, entryIDs(got), tc.name)
	}

	end := hours(-1)
	_, err = d.SetTimeEntryTimes(e1, hours(0), &end)
	assert.ErrorIs(t, err, ErrEndBeforeStart)
	end = hours(1.5)
	e, err := d.SetTimeEntryTimes(e1, hours(0.25), &end)
	require.NoError(t, err)
	assert.Equal(t, hours(0.25), e.Start)
	assert.Equal(t, hours(1.5), *e.End)

	e, err = d.SetTimeEntryAnnotation(e1, "  replaced PSU ")
	require.NoError(t, err)
	assert.Equal(t, "replaced PSU", e.Annotation)

	e, err = d.MoveTimeEntry(e1, s2.Task.ID)
	require.NoError(t, err)
	assert.Equal(t, s2.Task.ID, e.TaskID)

	_, err = d.DeleteTimeEntry(e2)
	require.NoError(t, err)
	got, err := d.ListTimeEntries(TimeEntryFilter{})
	require.NoError(t, err)
	assert.Equal(t, []string{e1, e3}, entryIDs(got), "deleted time entries are hidden")
	got, err = d.ListTimeEntries(TimeEntryFilter{IncludeDeleted: true})
	require.NoError(t, err)
	assert.Equal(t, []string{e1, e2, e3}, entryIDs(got))

	_, err = d.GetTimeEntry("nope")
	assert.ErrorIs(t, err, ErrNotFound)
}

func TestTimesStoredInUTC(t *testing.T) {
	d, _ := newTestDB(t)
	warsaw := time.FixedZone("CET", 3600)
	at := time.Date(2026, 12, 20, 11, 0, 0, 123456789, warsaw)
	_, s, err := d.Start("a", nil, at)
	require.NoError(t, err)
	e, err := d.GetTimeEntry(s.Entry.ID)
	require.NoError(t, err)
	assert.Equal(t, time.UTC, e.Start.Location())
	assert.Equal(t, time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC), e.Start, "UTC, whole seconds")
}

func TestLastTimeEntry(t *testing.T) {
	d, _ := newTestDB(t)
	_, err := d.LastTimeEntry()
	assert.ErrorIs(t, err, ErrNotFound)

	_, s1, err := d.Start("a", nil, hours(0))
	require.NoError(t, err)
	last, err := d.LastTimeEntry()
	require.NoError(t, err)
	assert.Equal(t, s1.Entry.ID, last.ID, "running one")

	_, err = d.StopRunning(hours(1))
	require.NoError(t, err)
	_, s2, err := d.Start("b", nil, hours(2))
	require.NoError(t, err)
	_, err = d.StopRunning(hours(3))
	require.NoError(t, err)
	// moved back so it started before b but ended after it
	end := hours(4)
	_, err = d.SetTimeEntryTimes(s1.Entry.ID, hours(0), &end)
	require.NoError(t, err)
	last, err = d.LastTimeEntry()
	require.NoError(t, err)
	assert.Equal(t, s1.Entry.ID, last.ID, "ended last")

	_, err = d.DeleteTimeEntry(s1.Entry.ID)
	require.NoError(t, err)
	last, err = d.LastTimeEntry()
	require.NoError(t, err)
	assert.Equal(t, s2.Entry.ID, last.ID, "deleted ones are ignored")
}

func TestAddTimeEntry(t *testing.T) {
	d, _ := newTestDB(t)
	_, running, err := d.Start("current", nil, hours(5))
	require.NoError(t, err)
	_, s, err := d.Start("stalled one", []string{"client:a"}, hours(0))
	require.NoError(t, err)
	_, err = d.SetTaskStatus(s.Task.ID, StatusStalled, false)
	require.NoError(t, err)
	_, err = d.StartTimeEntry(running.Task.ID, hours(6))
	require.NoError(t, err)

	find, e, err := d.AddTimeEntry("Stalled One", []string{"Client:A"}, hours(1), hours(2), utcDays)
	require.NoError(t, err)
	assert.Equal(t, s.Task.ID, find.Task.ID, "same task as start would use")
	assert.True(t, find.SpellingDiffers)
	assert.Equal(t, StatusStalled, find.Task.Status, "status is not changed")
	assert.Equal(t, hours(1), e.Start)
	assert.Equal(t, hours(2), *e.End)
	run, err := d.RunningTimeEntries()
	require.NoError(t, err)
	require.Len(t, run, 1, "the running time entry keeps running")
	assert.Equal(t, running.Task.ID, run[0].TaskID)

	find, e, err = d.AddTimeEntry("new", nil, hours(3), hours(3.5), utcDays)
	require.NoError(t, err)
	assert.True(t, find.Created)
	assert.True(t, find.Task.HasTimeEntries)
	stored, err := d.GetTimeEntry(e.ID)
	require.NoError(t, err)
	assert.Equal(t, find.Task.ID, stored.TaskID)

	_, _, err = d.AddTimeEntry("new", nil, hours(3), hours(2), utcDays)
	assert.ErrorIs(t, err, ErrEndBeforeStart)
	_, _, err = d.AddTimeEntry("", nil, hours(1), hours(2), utcDays)
	assert.ErrorIs(t, err, ErrEmptyName)
}

var utcDays = Days{Location: time.UTC}

// day returns a time on a November 2026 day in UTC. Tests of task days use
// dates before the tests were written, so that tasks created while the
// tests run are newer than their time entries.
func day(d int, clock string) time.Time {
	t, err := time.Parse("2006-01-02 15:04", "2026-11-01 "+clock)
	if err != nil {
		panic(err)
	}
	return t.AddDate(0, 0, d-1)
}

// setCreated gives a task without tags or time entries an ID created at the
// given time, as if it had been created then. It returns the new ID.
func setCreated(t *testing.T, d *DB, id string, at time.Time) string {
	t.Helper()
	u := uuid.Must(uuid.NewV7())
	ms := uint64(at.UnixMilli())
	for i := range 6 {
		u[i] = byte(ms >> (40 - 8*i))
	}
	require.NoError(t, d.d.Exec("UPDATE tasks SET id = ? WHERE id = ?", u.String(), id).Error)
	return u.String()
}

// addDone adds a finished time entry to a task and marks the task done.
func addDone(t *testing.T, d *DB, taskID string, start, end time.Time) {
	t.Helper()
	_, err := d.StartTimeEntry(taskID, start)
	require.NoError(t, err)
	_, err = d.StopRunning(end)
	require.NoError(t, err)
	_, err = d.SetTaskStatus(taskID, StatusDone, false)
	require.NoError(t, err)
}

func TestAddTimeEntryTaskDays(t *testing.T) {
	d, _ := newTestDB(t)
	// created on 11-01, time only on 11-30, done
	f, err := d.FindOrCreateTask("report", nil)
	require.NoError(t, err)
	report := setCreated(t, d, f.Task.ID, day(1, "09:00"))
	addDone(t, d, report, day(30, "06:00"), day(30, "08:00"))

	add := func(start, end time.Time) *FindResult {
		t.Helper()
		find, _, err := d.AddTimeEntry("report", nil, start, end, utcDays)
		require.NoError(t, err)
		return find
	}

	find := add(day(30, "12:00"), day(30, "13:00"))
	assert.Equal(t, report, find.Task.ID, "same day as its last time entry")
	assert.False(t, find.Created)
	assert.Equal(t, StatusDone, find.Task.Status, "stays done")
	find = add(day(15, "10:00"), day(15, "11:00"))
	assert.Equal(t, report, find.Task.ID, "between its creation and its last time entry")

	find = add(day(31, "10:00"), day(31, "11:00")) // 12-01
	assert.True(t, find.Created, "after its days")
	require.NotNil(t, find.Skipped)
	assert.Equal(t, report, find.Skipped.ID)
	require.NotNil(t, find.SkippedDays)
	assert.Equal(t, "2026-11-01 to 2026-11-30", find.SkippedDays.String())
	active := find.Task.ID

	find = add(day(34, "10:00"), day(34, "11:00"))
	assert.Equal(t, active, find.Task.ID, "the active task has no end")
	find = add(day(20, "10:00"), day(20, "11:00"))
	assert.Equal(t, report, find.Task.ID, "the done task is still used on its days")
	find = add(day(30, "23:00"), day(31, "01:00"))
	assert.Equal(t, active, find.Task.ID, "overlapping both, the newer task")
	find = add(day(-5, "10:00"), day(-5, "11:00"))
	assert.Equal(t, active, find.Task.ID, "before every task: the active one, a new task would duplicate it")
	assert.Nil(t, find.Skipped)
}

func TestAddTimeEntryCreatedAfterItsTime(t *testing.T) {
	d, _ := newTestDB(t)
	// created while the test runs, so after its only time entry
	find, _, err := d.AddTimeEntry("late entry", nil, day(5, "10:00"), day(5, "11:00"), utcDays)
	require.NoError(t, err)
	task := find.Task.ID
	_, err = d.SetTaskStatus(task, StatusDone, false)
	require.NoError(t, err)

	find, _, err = d.AddTimeEntry("late entry", nil, day(6, "10:00"), day(6, "11:00"), utcDays)
	require.NoError(t, err)
	assert.True(t, find.Created, "the days end with the last time entry, not with the creation")
	assert.Equal(t, "2026-11-05", find.SkippedDays.String())
}

func TestAddTimeEntryNewerTaskWins(t *testing.T) {
	d, _ := newTestDB(t)
	// two done tasks whose days overlap, as after instances were out of sync
	f, err := d.FindOrCreateTask("standup", nil)
	require.NoError(t, err)
	older := setCreated(t, d, f.Task.ID, day(1, "09:00"))
	addDone(t, d, older, day(5, "10:00"), day(5, "11:00"))
	f, err = d.FindOrCreateTask("standup", nil)
	require.NoError(t, err)
	require.True(t, f.Created)
	newer := setCreated(t, d, f.Task.ID, day(3, "09:00"))
	addDone(t, d, newer, day(10, "10:00"), day(10, "11:00"))

	for _, tc := range []struct {
		day  int
		want string
	}{
		{2, older},
		{4, newer},
		{5, newer},
		{8, newer},
	} {
		find, _, err := d.AddTimeEntry("standup", nil, day(tc.day, "12:00"), day(tc.day, "13:00"), utcDays)
		require.NoError(t, err)
		assert.Equal(t, tc.want, find.Task.ID, "day %d", tc.day)
	}
	find, _, err := d.AddTimeEntry("standup", nil, day(11, "12:00"), day(11, "13:00"), utcDays)
	require.NoError(t, err)
	assert.True(t, find.Created)
	assert.Equal(t, newer, find.Skipped.ID, "the newest done task is named")
	assert.Equal(t, "2026-11-03 to 2026-11-10", find.SkippedDays.String())
}

func TestAddTimeEntryDayEnd(t *testing.T) {
	d, _ := newTestDB(t)
	f, err := d.FindOrCreateTask("night shift", nil)
	require.NoError(t, err)
	night := setCreated(t, d, f.Task.ID, day(10, "09:00"))
	addDone(t, d, night, day(10, "22:00"), day(11, "00:00"))

	find, _, err := d.AddTimeEntry("night shift", nil, day(11, "03:00"), day(11, "04:00"),
		Days{Location: time.UTC, End: TimeOfDay{Hour: 6}})
	require.NoError(t, err)
	assert.Equal(t, night, find.Task.ID, "03:00 is still 11-10 when days end at 06:00")

	f, err = d.FindOrCreateTask("late", nil)
	require.NoError(t, err)
	late := setCreated(t, d, f.Task.ID, day(10, "09:00"))
	addDone(t, d, late, day(10, "22:00"), day(11, "00:00"))
	find, _, err = d.AddTimeEntry("late", nil, day(11, "03:00"), day(11, "04:00"), utcDays)
	require.NoError(t, err)
	assert.True(t, find.Created, "with days ending at midnight it is the next day, and ending at 00:00 has no time on it")
}

func TestAddTimeEntrySkipsDeleted(t *testing.T) {
	d, _ := newTestDB(t)
	find, _, err := d.AddTimeEntry("gone", nil, day(5, "10:00"), day(5, "11:00"), utcDays)
	require.NoError(t, err)
	gone := find.Task.ID
	_, err = d.DeleteTask(gone)
	require.NoError(t, err)

	find, _, err = d.AddTimeEntry("gone", nil, day(5, "12:00"), day(5, "13:00"), utcDays)
	require.NoError(t, err)
	assert.True(t, find.Created)
	require.NotNil(t, find.Skipped)
	assert.Equal(t, gone, find.Skipped.ID)
	assert.True(t, find.Skipped.Deleted)
	assert.Nil(t, find.SkippedDays)
}

func TestStopRunningAt(t *testing.T) {
	d, _ := newTestDB(t)
	_, a, err := d.Start("a", nil, hours(0))
	require.NoError(t, err)
	// a second running time entry, as sync can leave
	require.NoError(t, d.write(func(w *writer) error {
		e := &TimeEntry{ID: newID(), TaskID: a.Task.ID, Start: hours(2)}
		return w.create(EntityTimeEntry, e.ID, e, timeEntryFields(e))
	}))

	_, err = d.StopRunningAt(func(e TimeEntry) (time.Time, error) { return hours(1), nil })
	assert.ErrorIs(t, err, ErrEndBeforeStart)
	run, err := d.RunningTimeEntries()
	require.NoError(t, err)
	assert.Len(t, run, 2, "an error stops nothing")

	stopped, err := d.StopRunningAt(func(e TimeEntry) (time.Time, error) { return e.Start.Add(30 * time.Minute), nil })
	require.NoError(t, err)
	require.Len(t, stopped, 2)
	assert.Equal(t, hours(0.5), *stopped[0].End)
	assert.Equal(t, hours(2.5), *stopped[1].End)
	assert.Equal(t, a.Task.ID, stopped[0].TaskID)
}
