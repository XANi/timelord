package db

import (
	"errors"
	"fmt"
)

var (
	ErrNotFound        = errors.New("not found")
	ErrEmptyName       = errors.New("task name is empty")
	ErrSelfDependency  = errors.New("a task cannot wait for itself")
	ErrDependencyCycle = errors.New("tasks would wait for each other")
	ErrEndBeforeStart  = errors.New("end is before start")
	ErrTimeWithoutDate = errors.New("scheduled time needs a scheduled date")
)

// MergeRequiredError is returned when an edit would make a task a duplicate
// of another active task, which merges them permanently
// (doc/data-model.md#editing-tasks). Ask the user, then repeat the edit with
// allowMerge set.
type MergeRequiredError struct {
	TaskID string
	// Target is the oldest other task it would merge with.
	Target Task
}

func (e *MergeRequiredError) Error() string {
	return fmt.Sprintf("this makes the task a duplicate of %q and merges it permanently", e.Target.Name)
}

func notFound(entity, id string) error {
	return fmt.Errorf("%s %s: %w", entity, id, ErrNotFound)
}
