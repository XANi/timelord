package db

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
)

// Time entries returned by this package have TaskID resolved through merges:
// it is the task the user sees, not necessarily the one stored.

func timeEntryFields(e *TimeEntry) map[string]any {
	return map[string]any{
		"task_id":    e.TaskID,
		"start_at":   e.Start,
		"end_at":     nullable(e.End),
		"annotation": e.Annotation,
		"deleted":    e.Deleted,
	}
}

func getTimeEntry(tx *gorm.DB, id string) (*TimeEntry, error) {
	var e TimeEntry
	err := tx.Where("id = ?", id).Take(&e).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, notFound(EntityTimeEntry, id)
	}
	if err != nil {
		return nil, fmt.Errorf("reading time entry %s: %w", id, err)
	}
	return &e, nil
}

func resolveEntries(tx *gorm.DB, entries []TimeEntry) error {
	merges, err := loadMerges(tx)
	if err != nil {
		return err
	}
	for i := range entries {
		entries[i].TaskID = merges.root(entries[i].TaskID)
	}
	return nil
}

// StartResult tells what starting a time entry did (doc/cli.md#messages).
type StartResult struct {
	Entry TimeEntry
	// Stopped are the running time entries this start stopped.
	Stopped []TimeEntry
	// Reopened is true when the task was stalled and is open again.
	Reopened bool
	Task     *TaskInfo
}

// Start finds or creates the task with this name and tags and starts a time
// entry on it, in one transaction (doc/data-model.md#starting-a-time-entry).
// The interface must apply normalize.FixTagTypos to user input first.
func (d *DB) Start(name string, tags []string, at time.Time) (*FindResult, *StartResult, error) {
	var find *FindResult
	var start *StartResult
	err := d.write(func(w *writer) error {
		var err error
		if find, err = w.findOrCreate(name, tags); err != nil {
			return err
		}
		if start, err = w.startTimeEntry(find.Task.ID, at); err != nil {
			return err
		}
		find.Task = start.Task
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return find, start, nil
}

// AddTimeEntry adds a finished time entry, for time spent in the past, to
// the task with this name and tags that has time on the same days, a done
// one included; otherwise to the active task, or to a new task
// (doc/data-model.md#adding-past-time). days says where days begin and end.
// Running time entries and the task's status are left as they are.
func (d *DB) AddTimeEntry(name string, tags []string, start, end time.Time, days Days) (*FindResult, *TimeEntry, error) {
	start, end = dbTime(start), dbTime(end)
	if end.Before(start) {
		return nil, nil, ErrEndBeforeStart
	}
	var find *FindResult
	entry := &TimeEntry{ID: newID(), Start: start, End: &end}
	err := d.write(func(w *writer) error {
		var err error
		if find, err = w.findForPast(name, tags, start, end, days); err != nil {
			return err
		}
		entry.TaskID = find.Task.ID
		if err := w.create(EntityTimeEntry, entry.ID, entry, timeEntryFields(entry)); err != nil {
			return err
		}
		find.Task, err = loadTaskInfo(w.tx, find.Task.ID)
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	return find, entry, nil
}

// StartTimeEntry starts a time entry on an existing task at the given time,
// stopping every running time entry. A stalled task is reopened; other
// statuses are left as they are.
func (d *DB) StartTimeEntry(taskID string, at time.Time) (*StartResult, error) {
	var res *StartResult
	err := d.write(func(w *writer) error {
		var err error
		res, err = w.startTimeEntry(taskID, at)
		return err
	})
	return res, err
}

func (w *writer) startTimeEntry(taskID string, at time.Time) (*StartResult, error) {
	task, err := resolveTask(w.tx, taskID)
	if err != nil {
		return nil, err
	}
	at = dbTime(at)
	res := &StartResult{}
	if res.Stopped, err = w.stopRunning(at); err != nil {
		return nil, err
	}
	res.Entry = TimeEntry{ID: newID(), TaskID: task.ID, Start: at}
	if err := w.create(EntityTimeEntry, res.Entry.ID, &res.Entry, timeEntryFields(&res.Entry)); err != nil {
		return nil, err
	}
	if task.Status == StatusStalled {
		if err := w.update(EntityTask, task.ID, map[string]any{"status": StatusOpen}, nil); err != nil {
			return nil, err
		}
		res.Reopened = true
	}
	if res.Task, err = loadTaskInfo(w.tx, task.ID); err != nil {
		return nil, err
	}
	return res, nil
}

// stopRunning ends every running time entry at the given time, or at its
// own start if that is later.
func (w *writer) stopRunning(at time.Time) ([]TimeEntry, error) {
	return w.stopRunningWith(func(e TimeEntry) (time.Time, error) {
		if at.Before(e.Start) {
			return e.Start, nil
		}
		return at, nil
	})
}

// stopRunningWith ends every running time entry at the time end returns for
// it. Entries passed to end have TaskID resolved.
func (w *writer) stopRunningWith(end func(e TimeEntry) (time.Time, error)) ([]TimeEntry, error) {
	var running []TimeEntry
	if err := w.tx.Where("end_at IS NULL AND deleted = ?", false).Order("start_at, id").Find(&running).Error; err != nil {
		return nil, fmt.Errorf("reading running time entries: %w", err)
	}
	if err := resolveEntries(w.tx, running); err != nil {
		return nil, err
	}
	for i := range running {
		e := &running[i]
		at, err := end(*e)
		if err != nil {
			return nil, err
		}
		at = dbTime(at)
		if at.Before(e.Start) {
			return nil, ErrEndBeforeStart
		}
		if err := w.update(EntityTimeEntry, e.ID, map[string]any{"end_at": at}, nil); err != nil {
			return nil, err
		}
		e.End = &at
	}
	return running, nil
}

// StopRunning stops every running time entry at the given time, or at its
// own start if that is later.
func (d *DB) StopRunning(at time.Time) ([]TimeEntry, error) {
	var stopped []TimeEntry
	err := d.write(func(w *writer) error {
		var err error
		stopped, err = w.stopRunning(dbTime(at))
		return err
	})
	return stopped, err
}

// StopRunningAt stops every running time entry at the time end returns for
// it, for stopping in the past. It is one transaction: an error from end, or
// an end before the time entry's start (ErrEndBeforeStart), stops nothing.
func (d *DB) StopRunningAt(end func(e TimeEntry) (time.Time, error)) ([]TimeEntry, error) {
	var stopped []TimeEntry
	err := d.write(func(w *writer) error {
		var err error
		stopped, err = w.stopRunningWith(end)
		return err
	})
	return stopped, err
}

// RunningTimeEntries returns the running time entries, oldest first.
func (d *DB) RunningTimeEntries() ([]TimeEntry, error) {
	var running []TimeEntry
	if err := d.d.Where("end_at IS NULL AND deleted = ?", false).Order("start_at, id").Find(&running).Error; err != nil {
		return nil, fmt.Errorf("reading running time entries: %w", err)
	}
	return running, resolveEntries(d.d, running)
}

// LastTimeEntry returns the time entry that ran most recently, ignoring
// deleted ones: the latest started running one, otherwise the one that ended
// last. It returns ErrNotFound when there is none.
func (d *DB) LastTimeEntry() (*TimeEntry, error) {
	var e TimeEntry
	err := d.d.Where("deleted = ?", false).
		Order("end_at IS NOT NULL, end_at DESC, start_at DESC, id DESC").
		Take(&e).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("last time entry: %w", ErrNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("reading last time entry: %w", err)
	}
	entries := []TimeEntry{e}
	if err := resolveEntries(d.d, entries); err != nil {
		return nil, err
	}
	return &entries[0], nil
}

// GetTimeEntry returns a time entry, deleted or not.
func (d *DB) GetTimeEntry(id string) (*TimeEntry, error) {
	e, err := getTimeEntry(d.d, id)
	if err != nil {
		return nil, err
	}
	entries := []TimeEntry{*e}
	if err := resolveEntries(d.d, entries); err != nil {
		return nil, err
	}
	return &entries[0], nil
}

type TimeEntryFilter struct {
	// From and To select time entries overlapping [From, To); zero means
	// unbounded. Running time entries extend to infinity.
	From, To time.Time
	// TaskID selects the time entries of one task, including tasks merged
	// into it.
	TaskID         string
	IncludeDeleted bool
}

// ListTimeEntries returns time entries ordered by start.
func (d *DB) ListTimeEntries(f TimeEntryFilter) ([]TimeEntry, error) {
	q := d.d.Model(&TimeEntry{})
	if !f.IncludeDeleted {
		q = q.Where("deleted = ?", false)
	}
	if !f.To.IsZero() {
		q = q.Where("start_at < ?", dbTime(f.To))
	}
	if !f.From.IsZero() {
		q = q.Where("(end_at IS NULL OR end_at > ?)", dbTime(f.From))
	}
	if f.TaskID != "" {
		task, err := resolveTask(d.d, f.TaskID)
		if err != nil {
			return nil, err
		}
		group, err := mergeGroup(d.d, task.ID)
		if err != nil {
			return nil, err
		}
		q = q.Where("task_id IN ?", groupIDs(group))
	}
	var entries []TimeEntry
	if err := q.Order("start_at, id").Find(&entries).Error; err != nil {
		return nil, fmt.Errorf("listing time entries: %w", err)
	}
	return entries, resolveEntries(d.d, entries)
}

// editTimeEntry runs fn on a time entry in one transaction and returns it
// afterwards.
func (d *DB) editTimeEntry(id string, fn func(w *writer, e *TimeEntry) error) (*TimeEntry, error) {
	err := d.write(func(w *writer) error {
		e, err := getTimeEntry(w.tx, id)
		if err != nil {
			return err
		}
		return fn(w, e)
	})
	if err != nil {
		return nil, err
	}
	return d.GetTimeEntry(id)
}

// SetTimeEntryTimes changes start and end; a nil end makes it running again.
func (d *DB) SetTimeEntryTimes(id string, start time.Time, end *time.Time) (*TimeEntry, error) {
	start = dbTime(start)
	var endValue any
	if end != nil {
		e := dbTime(*end)
		if e.Before(start) {
			return nil, ErrEndBeforeStart
		}
		endValue = e
	}
	return d.editTimeEntry(id, func(w *writer, e *TimeEntry) error {
		return w.update(EntityTimeEntry, e.ID, map[string]any{"start_at": start, "end_at": endValue}, nil)
	})
}

// SetTimeEntryAnnotation sets the annotation; empty removes it.
func (d *DB) SetTimeEntryAnnotation(id, annotation string) (*TimeEntry, error) {
	return d.editTimeEntry(id, func(w *writer, e *TimeEntry) error {
		return w.update(EntityTimeEntry, e.ID, map[string]any{"annotation": strings.TrimSpace(annotation)}, nil)
	})
}

// MoveTimeEntry moves a time entry to another task.
func (d *DB) MoveTimeEntry(id, taskID string) (*TimeEntry, error) {
	return d.editTimeEntry(id, func(w *writer, e *TimeEntry) error {
		task, err := resolveTask(w.tx, taskID)
		if err != nil {
			return err
		}
		return w.update(EntityTimeEntry, e.ID, map[string]any{"task_id": task.ID}, nil)
	})
}

// DeleteTimeEntry hides a time entry everywhere, reports included.
func (d *DB) DeleteTimeEntry(id string) (*TimeEntry, error) {
	return d.editTimeEntry(id, func(w *writer, e *TimeEntry) error {
		return w.update(EntityTimeEntry, e.ID, map[string]any{"deleted": true}, nil)
	})
}
