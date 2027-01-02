package db

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseAlias(t *testing.T) {
	for in, want := range map[string]Alias{
		"@1":     {Task: 1},
		"@12":    {Task: 12},
		"@3-2":   {Task: 3, Entry: 2},
		"@10-15": {Task: 10, Entry: 15},
	} {
		got, ok := ParseAlias(in)
		assert.True(t, ok, in)
		assert.Equal(t, want, got, in)
		assert.Equal(t, in, got.String())
	}
	for _, in := range []string{"", "@", "1", "@0", "@3-0", "@3-", "@-2", "@a", "@3-2-1", "@ 3", "@+3", "@-3", "@1234567890", "a@3"} {
		_, ok := ParseAlias(in)
		assert.False(t, ok, in)
	}
}

func TestAliases(t *testing.T) {
	d, rec := newTestDB(t)
	start := func(name string, at, end float64) TimeEntry {
		_, s, err := d.Start(name, nil, hours(at))
		require.NoError(t, err)
		_, err = d.StopRunning(hours(end))
		require.NoError(t, err)
		e, err := d.GetTimeEntry(s.Entry.ID)
		require.NoError(t, err)
		return *e
	}
	a1 := start("a", 0, 1)
	b1 := start("b", 1, 2)
	a2 := start("a", 2, 3)
	ops := len(rec.ops)

	got, err := d.EntryAliases([]TimeEntry{a1, b1, a2}, hours(4))
	require.NoError(t, err)
	assert.Equal(t, map[string]Alias{a1.ID: {1, 1}, b1.ID: {2, 1}, a2.ID: {1, 2}}, got,
		"tasks in the order they first appear, time entries per task")
	assert.Len(t, rec.ops, ops, "aliases are local only")

	// the same again, in another order: nothing changes
	got, err = d.EntryAliases([]TimeEntry{a2, b1}, hours(5))
	require.NoError(t, err)
	assert.Equal(t, map[string]Alias{a2.ID: {1, 2}, b1.ID: {2, 1}}, got)

	task, entry, err := d.ResolveAlias(Alias{Task: 1}, hours(5))
	require.NoError(t, err)
	assert.Equal(t, "a", task.Name)
	assert.Nil(t, entry)
	task, entry, err = d.ResolveAlias(Alias{Task: 1, Entry: 2}, hours(5))
	require.NoError(t, err)
	assert.Equal(t, "a", task.Name)
	assert.Equal(t, a2.ID, entry.ID)
	for _, al := range []Alias{{Task: 3}, {Task: 1, Entry: 3}, {Task: 2, Entry: 2}} {
		_, _, err = d.ResolveAlias(al, hours(5))
		assert.ErrorIs(t, err, ErrUnknownAlias, al.String())
		assert.ErrorContains(t, err, "unknown alias "+al.String())
	}

	// a deleted time entry keeps its alias, so deleting twice is noticed
	_, err = d.DeleteTimeEntry(a2.ID)
	require.NoError(t, err)
	_, entry, err = d.ResolveAlias(Alias{Task: 1, Entry: 2}, hours(5))
	require.NoError(t, err)
	assert.True(t, entry.Deleted)

	// a moved time entry gets a number under its new task
	moved, err := d.MoveTimeEntry(a1.ID, b1.TaskID)
	require.NoError(t, err)
	got, err = d.EntryAliases([]TimeEntry{*moved}, hours(5))
	require.NoError(t, err)
	assert.Equal(t, Alias{Task: 2, Entry: 2}, got[a1.ID])
	_, _, err = d.ResolveAlias(Alias{Task: 1, Entry: 1}, hours(5))
	assert.ErrorIs(t, err, ErrUnknownAlias)
}

func TestAliasesExpire(t *testing.T) {
	d, _ := newTestDB(t)
	var ids []string
	for _, name := range []string{"a", "b", "c", "d"} {
		find, err := d.FindOrCreateTask(name, nil)
		require.NoError(t, err)
		ids = append(ids, find.Task.ID)
	}
	a, b, c, dd := ids[0], ids[1], ids[2], ids[3]
	day := 24 * time.Hour

	got, err := d.TaskAliases([]string{a, b, c}, t0)
	require.NoError(t, err)
	assert.Equal(t, map[string]Alias{a: {Task: 1}, b: {Task: 2}, c: {Task: 3}}, got)

	// b is shown again later, so only a and c expire
	_, err = d.TaskAliases([]string{b}, t0.Add(3*day))
	require.NoError(t, err)
	later := t0.Add(AliasExpiry + time.Hour)
	_, _, err = d.ResolveAlias(Alias{Task: 3}, later)
	require.NoError(t, err, "an expired alias works until its number is needed")

	got, err = d.TaskAliases([]string{dd}, later.Add(time.Minute))
	require.NoError(t, err)
	assert.Equal(t, Alias{Task: 1}, got[dd], "the lowest free number")
	_, _, err = d.ResolveAlias(Alias{Task: 2}, later)
	require.NoError(t, err, "b was shown within the expiry")
	task, _, err := d.ResolveAlias(Alias{Task: 3}, later)
	require.NoError(t, err, "using an alias counts as showing it")
	assert.Equal(t, "c", task.Name)

	got, err = d.TaskAliases([]string{a, b, c}, later.Add(time.Minute))
	require.NoError(t, err)
	assert.Equal(t, map[string]Alias{a: {Task: 4}, b: {Task: 2}, c: {Task: 3}}, got)
}

func TestAliasOfMergedTask(t *testing.T) {
	d, _ := newTestDB(t)
	a, err := d.FindOrCreateTask("a", nil)
	require.NoError(t, err)
	b, err := d.FindOrCreateTask("b", nil)
	require.NoError(t, err)
	_, err = d.TaskAliases([]string{b.Task.ID}, t0)
	require.NoError(t, err)
	_, err = d.RenameTask(b.Task.ID, "a", true)
	require.NoError(t, err)
	task, _, err := d.ResolveAlias(Alias{Task: 1}, t0)
	require.NoError(t, err)
	assert.Equal(t, a.Task.ID, task.ID, "resolves to the task it was merged into")
}

func TestAliasesExpireWithTimeEntries(t *testing.T) {
	d, _ := newTestDB(t)
	_, s, err := d.Start("old", nil, hours(0))
	require.NoError(t, err)
	got, err := d.EntryAliases([]TimeEntry{s.Entry}, t0)
	require.NoError(t, err)
	assert.Equal(t, Alias{Task: 1, Entry: 1}, got[s.Entry.ID])

	find, err := d.FindOrCreateTask("new", nil)
	require.NoError(t, err)
	later := t0.Add(AliasExpiry + time.Hour)
	tasks, err := d.TaskAliases([]string{find.Task.ID}, later)
	require.NoError(t, err)
	assert.Equal(t, Alias{Task: 1}, tasks[find.Task.ID], "the expired number goes to the new task")
	_, _, err = d.ResolveAlias(Alias{Task: 1, Entry: 1}, later)
	assert.ErrorIs(t, err, ErrUnknownAlias, "the old task's time entries lost theirs with it")

	got, err = d.EntryAliases([]TimeEntry{s.Entry}, later)
	require.NoError(t, err)
	assert.Equal(t, Alias{Task: 2, Entry: 1}, got[s.Entry.ID])
}
