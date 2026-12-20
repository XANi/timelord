package db

import (
	"testing"
	"time"

	"github.com/XANi/timelord/normalize"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFindOrCreateTask(t *testing.T) {
	d, _ := newTestDB(t)

	r1, err := d.FindOrCreateTask("TaskA", []string{"project:A"})
	require.NoError(t, err)
	assert.True(t, r1.Created)
	assert.Equal(t, []string{"project:A"}, r1.NewTags)
	assert.Equal(t, StatusNew, r1.Task.DisplayStatus())

	r2, err := d.FindOrCreateTask("  taska ", []string{"Project : a", "project:a"})
	require.NoError(t, err)
	assert.False(t, r2.Created)
	assert.Equal(t, r1.Task.ID, r2.Task.ID)
	assert.True(t, r2.SpellingDiffers)
	assert.Empty(t, r2.NewTags)
	assert.Equal(t, "TaskA", r2.Task.Name, "stored spelling is not changed by input")
	assert.Equal(t, []string{"project:A"}, r2.Task.TagNames())

	r3, err := d.FindOrCreateTask("TaskA", []string{"project:A"})
	require.NoError(t, err)
	assert.False(t, r3.SpellingDiffers)

	r4, err := d.FindOrCreateTask("TaskA", []string{"project:B"})
	require.NoError(t, err)
	assert.True(t, r4.Created, "same name with other tags is another task")
	assert.NotEqual(t, r1.Task.ID, r4.Task.ID)

	r5, err := d.FindOrCreateTask("TaskA", nil)
	require.NoError(t, err)
	assert.True(t, r5.Created, "same name without tags is another task")

	_, err = d.FindOrCreateTask(" ", nil)
	assert.ErrorIs(t, err, ErrEmptyName)
	_, err = d.FindOrCreateTask("x", []string{"client:"})
	var te *normalize.InvalidTagError
	assert.ErrorAs(t, err, &te)

	tags, err := d.ListTags()
	require.NoError(t, err)
	assert.Len(t, tags, 2)
}

func TestStart(t *testing.T) {
	d, _ := newTestDB(t)

	findA, startA, err := d.Start("a", nil, t0)
	require.NoError(t, err)
	assert.True(t, findA.Created)
	assert.Empty(t, startA.Stopped)
	assert.Nil(t, startA.Entry.End)
	assert.Equal(t, StatusOpen, startA.Task.DisplayStatus(), "not new once it has time")
	a := findA.Task.ID

	findB, startB, err := d.Start("b", nil, hours(1))
	require.NoError(t, err)
	require.Len(t, startB.Stopped, 1)
	assert.Equal(t, startA.Entry.ID, startB.Stopped[0].ID)
	assert.Equal(t, hours(1), *startB.Stopped[0].End)
	b := findB.Task.ID
	running, err := d.RunningTimeEntries()
	require.NoError(t, err)
	require.Len(t, running, 1)
	assert.Equal(t, b, running[0].TaskID)

	// stalled is reopened
	_, err = d.SetTaskStatus(a, StatusStalled, false)
	require.NoError(t, err)
	_, s, err := d.Start("a", nil, hours(2))
	require.NoError(t, err)
	assert.True(t, s.Reopened)
	assert.Equal(t, StatusOpen, s.Task.Status)

	// waiting and scheduled are left alone
	for _, st := range []Status{StatusWaiting, StatusScheduled} {
		_, err = d.SetTaskStatus(b, st, false)
		require.NoError(t, err)
		s, err = d.StartTimeEntry(b, hours(3))
		require.NoError(t, err)
		assert.False(t, s.Reopened)
		assert.Equal(t, st, s.Task.Status)
	}

	// done: a new task is started
	_, err = d.SetTaskStatus(a, StatusDone, false)
	require.NoError(t, err)
	f, _, err := d.Start("A", nil, hours(4))
	require.NoError(t, err)
	assert.True(t, f.Created)
	require.NotNil(t, f.Skipped)
	assert.Equal(t, a, f.Skipped.ID)
	assert.NotEqual(t, a, f.Task.ID)

	// deleted: a new task is started
	_, err = d.DeleteTask(b)
	require.NoError(t, err)
	f, _, err = d.Start("b", nil, hours(5))
	require.NoError(t, err)
	assert.True(t, f.Created)
	require.NotNil(t, f.Skipped)
	assert.True(t, f.Skipped.Deleted)

	stopped, err := d.StopRunning(hours(6))
	require.NoError(t, err)
	assert.Len(t, stopped, 1)
	running, err = d.RunningTimeEntries()
	require.NoError(t, err)
	assert.Empty(t, running)
}

func TestMergeOnRename(t *testing.T) {
	d, _ := newTestDB(t)
	older, _, err := d.Start("Fix printer", []string{"client:a"}, t0)
	require.NoError(t, err)
	newer, _, err := d.Start("fix the printer", []string{"client:a"}, hours(1))
	require.NoError(t, err)
	_, err = d.SetTaskComment(newer.Task.ID, "toner")
	require.NoError(t, err)
	deadline, _ := ParseDate("2026-12-24")
	_, err = d.SetTaskDeadline(newer.Task.ID, &deadline)
	require.NoError(t, err)

	_, err = d.RenameTask(newer.Task.ID, "FIX PRINTER", false)
	var me *MergeRequiredError
	require.ErrorAs(t, err, &me)
	assert.Equal(t, older.Task.ID, me.Target.ID)
	got, err := d.GetTask(newer.Task.ID)
	require.NoError(t, err)
	assert.Equal(t, "fix the printer", got.Name, "refused edit is rolled back")

	merged, err := d.RenameTask(newer.Task.ID, "FIX PRINTER", true)
	require.NoError(t, err)
	assert.Equal(t, older.Task.ID, merged.ID, "the oldest task wins")
	assert.Equal(t, "Fix printer", merged.Name, "name comes from the winner")
	assert.Equal(t, "toner", merged.Comment, "oldest non-empty comment")
	assert.Equal(t, &deadline, merged.Deadline, "oldest non-empty deadline")
	assert.Equal(t, []string{newer.Task.ID}, merged.MergedIDs)

	got, err = d.GetTask(newer.Task.ID)
	require.NoError(t, err)
	assert.Equal(t, older.Task.ID, got.ID, "merged ID resolves to the winner")
	entries, err := d.ListTimeEntries(TimeEntryFilter{TaskID: older.Task.ID})
	require.NoError(t, err)
	require.Len(t, entries, 2)
	for _, e := range entries {
		assert.Equal(t, older.Task.ID, e.TaskID)
	}
	tasks, err := d.ListTasks(TaskFilter{})
	require.NoError(t, err)
	assert.Len(t, tasks, 1)
	f, err := d.FindOrCreateTask("fix printer", []string{"client:a"})
	require.NoError(t, err)
	assert.Equal(t, older.Task.ID, f.Task.ID)

	// editing a merged field writes the winner and clears the losers, so
	// clearing it really clears it
	got, err = d.SetTaskComment(older.Task.ID, "")
	require.NoError(t, err)
	assert.Empty(t, got.Comment)
	raw, err := getTask(d.d, newer.Task.ID)
	require.NoError(t, err)
	assert.Empty(t, raw.Comment)
	assert.NotNil(t, raw.Deadline, "other fields of the loser are untouched")
}

func TestMergeOnTagChangeAndReopen(t *testing.T) {
	d, _ := newTestDB(t)
	a, err := d.FindOrCreateTask("deploy", []string{"client:a"})
	require.NoError(t, err)
	b, err := d.FindOrCreateTask("deploy", []string{"client:b"})
	require.NoError(t, err)

	_, err = d.RemoveTaskTags(b.Task.ID, []string{"Client:B"}, false)
	require.NoError(t, err, "deploy without tags is not a duplicate")
	info, newTags, err := d.AddTaskTags(b.Task.ID, []string{"client: a", "urgent"}, false)
	require.NoError(t, err, "deploy [client:a urgent] is not a duplicate")
	assert.Equal(t, []string{"urgent"}, newTags)
	assert.Equal(t, []string{"client:a", "urgent"}, info.TagNames())
	_, err = d.RemoveTaskTags(b.Task.ID, []string{"urgent"}, false)
	var me *MergeRequiredError
	require.ErrorAs(t, err, &me)
	assert.Equal(t, a.Task.ID, me.Target.ID)

	// reopening a done task that has an active duplicate
	c, err := d.FindOrCreateTask("monthly backup", nil)
	require.NoError(t, err)
	_, err = d.SetTaskStatus(c.Task.ID, StatusDone, false)
	require.NoError(t, err)
	c2, err := d.FindOrCreateTask("monthly backup", nil)
	require.NoError(t, err)
	assert.True(t, c2.Created)
	_, err = d.SetTaskStatus(c.Task.ID, StatusOpen, false)
	require.ErrorAs(t, err, &me)
	_, err = d.DeleteTask(c2.Task.ID)
	require.NoError(t, err)
	_, err = d.SetTaskStatus(c.Task.ID, StatusOpen, false)
	require.NoError(t, err, "deleted tasks are not duplicates")
	_, err = d.UndeleteTask(c2.Task.ID, false)
	require.ErrorAs(t, err, &me)
}

func TestDependencies(t *testing.T) {
	d, _ := newTestDB(t)
	mk := func(name string) string {
		r, err := d.FindOrCreateTask(name, nil)
		require.NoError(t, err)
		return r.Task.ID
	}
	a, b, c := mk("a"), mk("b"), mk("c")

	_, err := d.AddTaskDependency(a, b)
	require.NoError(t, err)
	_, err = d.AddTaskDependency(a, a)
	assert.ErrorIs(t, err, ErrSelfDependency)
	_, err = d.AddTaskDependency(b, a)
	assert.ErrorIs(t, err, ErrDependencyCycle)
	_, err = d.AddTaskDependency(b, c)
	require.NoError(t, err)
	_, err = d.AddTaskDependency(c, a)
	assert.ErrorIs(t, err, ErrDependencyCycle, "a → b → c → a")
	info, err := d.AddTaskDependency(a, c)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{b, c}, info.Dependencies, "a task can wait for several tasks")

	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.Local)
	visible := func() []string {
		tasks, err := d.ListTasks(TaskFilter{Autocomplete: true, Now: now})
		require.NoError(t, err)
		var names []string
		for _, t := range tasks {
			names = append(names, t.Name)
		}
		return names
	}
	_, err = d.SetTaskStatus(a, StatusWaiting, false)
	require.NoError(t, err)
	assert.Equal(t, []string{"b", "c"}, visible(), "a waits for b and c")
	_, err = d.SetTaskStatus(b, StatusDone, false)
	require.NoError(t, err)
	assert.Equal(t, []string{"c"}, visible(), "a still waits for c; done b is hidden")
	_, err = d.DeleteTask(c)
	require.NoError(t, err)
	assert.Equal(t, []string{"a"}, visible(), "a deleted dependency no longer blocks")

	until, _ := ParseDate("2026-12-21")
	_, err = d.SetTaskWaitingUntil(a, &until)
	require.NoError(t, err)
	assert.Empty(t, visible(), "waiting until tomorrow")
	now = time.Date(2026, 12, 21, 0, 0, 0, 0, time.Local)
	assert.Equal(t, []string{"a"}, visible(), "date reached at midnight")

	info, err = d.RemoveTaskDependency(a, b)
	require.NoError(t, err)
	assert.Equal(t, []string{c}, info.Dependencies)
	info, err = d.AddTaskDependency(a, b)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{b, c}, info.Dependencies, "a removed dependency can be added back")
}

func TestScheduledAutocomplete(t *testing.T) {
	d, _ := newTestDB(t)
	r, err := d.FindOrCreateTask("dentist", nil)
	require.NoError(t, err)
	date, _ := ParseDate("2026-12-01")
	tod, _ := ParseTimeOfDay("15:00")
	_, err = d.SetTaskSchedule(r.Task.ID, nil, &tod)
	assert.ErrorIs(t, err, ErrTimeWithoutDate)
	info, err := d.SetTaskSchedule(r.Task.ID, &date, &tod)
	require.NoError(t, err)
	assert.Equal(t, "2026-12-01", info.ScheduledDate.String())
	assert.Equal(t, "15:00", info.ScheduledTime.String())
	_, err = d.SetTaskStatus(r.Task.ID, StatusScheduled, false)
	require.NoError(t, err)

	count := func(now time.Time) int {
		tasks, err := d.ListTasks(TaskFilter{Autocomplete: true, Now: now})
		require.NoError(t, err)
		return len(tasks)
	}
	assert.Equal(t, 0, count(time.Date(2026, 11, 30, 23, 59, 0, 0, time.Local)))
	assert.Equal(t, 1, count(time.Date(2026, 12, 1, 0, 0, 0, 0, time.Local)), "day granularity, time ignored")

	all, err := d.ListTasks(TaskFilter{})
	require.NoError(t, err)
	assert.Len(t, all, 1, "hidden only from autocomplete")

	info, err = d.SetTaskSchedule(r.Task.ID, nil, nil)
	require.NoError(t, err)
	assert.Nil(t, info.ScheduledDate)
	assert.Nil(t, info.ScheduledTime)
	assert.Equal(t, 1, count(time.Date(2026, 11, 30, 0, 0, 0, 0, time.Local)), "no date, no restriction")
}

func TestListTasksFilters(t *testing.T) {
	d, _ := newTestDB(t)
	mk := func(name string) string {
		r, err := d.FindOrCreateTask(name, nil)
		require.NoError(t, err)
		return r.Task.ID
	}
	open, done, deleted := mk("open"), mk("done"), mk("deleted")
	_, err := d.SetTaskStatus(done, StatusDone, false)
	require.NoError(t, err)
	_, err = d.DeleteTask(deleted)
	require.NoError(t, err)

	for _, tc := range []struct {
		f    TaskFilter
		want []string
	}{
		{TaskFilter{}, []string{open}},
		{TaskFilter{IncludeDone: true}, []string{open, done}},
		{TaskFilter{IncludeDeleted: true}, []string{open, deleted}},
		{TaskFilter{IncludeDone: true, IncludeDeleted: true, Autocomplete: true}, []string{open}},
	} {
		tasks, err := d.ListTasks(tc.f)
		require.NoError(t, err)
		want := tc.want
		assert.ElementsMatch(t, want, ids(tasks), "%+v", tc.f)
	}
}
