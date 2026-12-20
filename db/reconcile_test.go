package db

import (
	"testing"

	"github.com/XANi/timelord/normalize"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// insertTask creates a task without looking for an existing one, like an
// import from another instance would.
func insertTask(t *testing.T, d *DB, name string) string {
	t.Helper()
	norm := normalize.Name(name)
	task := &Task{ID: newID(), Name: name, Status: StatusOpen, NormalizedName: norm, IdentityKey: identityKey(norm, nil)}
	require.NoError(t, d.write(func(w *writer) error {
		return w.create(EntityTask, task.ID, task, taskFields(task))
	}))
	return task.ID
}

func insertRunning(t *testing.T, d *DB, taskID string, h float64) string {
	t.Helper()
	e := &TimeEntry{ID: newID(), TaskID: taskID, Start: hours(h)}
	require.NoError(t, d.write(func(w *writer) error {
		return w.create(EntityTimeEntry, e.ID, e, timeEntryFields(e))
	}))
	return e.ID
}

func TestReconcile(t *testing.T) {
	d, _ := newTestDB(t)
	a1 := insertTask(t, d, "Backup")
	a2 := insertTask(t, d, "backup")
	a3 := insertTask(t, d, "BACKUP")
	done := insertTask(t, d, "backup ")
	_, err := d.SetTaskStatus(done, StatusDone, false)
	require.NoError(t, err)
	other := insertTask(t, d, "restore")

	older := insertRunning(t, d, a2, 1)
	newer := insertRunning(t, d, other, 2)

	res, err := d.Reconcile()
	require.NoError(t, err)
	assert.Equal(t, &ReconcileResult{Merged: 2, Stopped: 1}, res)

	info, err := d.GetTask(a3)
	require.NoError(t, err)
	assert.Equal(t, a1, info.ID, "oldest task wins")
	assert.ElementsMatch(t, []string{a2, a3}, info.MergedIDs)
	doneInfo, err := d.GetTask(done)
	require.NoError(t, err)
	assert.Equal(t, done, doneInfo.ID, "done tasks are not merged")

	e, err := d.GetTimeEntry(older)
	require.NoError(t, err)
	assert.Equal(t, a1, e.TaskID, "time entry resolved to the winner")
	assert.Equal(t, hours(2), *e.End, "stopped at the start of the latest")
	e, err = d.GetTimeEntry(newer)
	require.NoError(t, err)
	assert.Nil(t, e.End)

	res, err = d.Reconcile()
	require.NoError(t, err)
	assert.Equal(t, &ReconcileResult{}, res, "nothing left to do")
}

func TestMergedDependenciesAndSchedule(t *testing.T) {
	d, _ := newTestDB(t)
	winner := insertTask(t, d, "install")
	loser := insertTask(t, d, "Install")
	dep := insertTask(t, d, "order parts")

	date, _ := ParseDate("2026-12-30")
	tod, _ := ParseTimeOfDay("09:00")
	_, err := d.SetTaskSchedule(loser, &date, &tod)
	require.NoError(t, err)
	_, err = d.AddTaskDependency(loser, dep)
	require.NoError(t, err)
	// a dependency between the two duplicates becomes a self-dependency
	_, err = d.AddTaskDependency(winner, loser)
	require.NoError(t, err)

	_, err = d.Reconcile()
	require.NoError(t, err)
	info, err := d.GetTask(winner)
	require.NoError(t, err)
	assert.Equal(t, winner, info.ID)
	assert.Equal(t, []string{dep}, info.Dependencies,
		"the winner's only dependency is now on itself, so the loser's set is used")
	assert.Equal(t, "2026-12-30", info.ScheduledDate.String(), "schedule from the loser")
	assert.Equal(t, "09:00", info.ScheduledTime.String())

	// editing dependencies of the merged task writes them to the winner
	other := insertTask(t, d, "test")
	info, err = d.AddTaskDependency(winner, other)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{dep, other}, info.Dependencies)
	var loserDeps int64
	require.NoError(t, d.d.Model(&TaskDependency{}).Where("task_id = ? AND deleted = ?", loser, false).Count(&loserDeps).Error)
	assert.Zero(t, loserDeps, "loser dependencies are emptied")
}
