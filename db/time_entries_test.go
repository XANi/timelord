package db

import (
	"testing"
	"time"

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
