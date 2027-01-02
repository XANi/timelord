package db

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
)

// Alias is a short, local reference to a task (@3) or to a time entry
// (@3-2, the second numbered time entry of task @3), for typing on the
// command line instead of a task's name and tags
// (doc/data-model.md#alias). Aliases are local only: every instance
// numbers its own, and a number goes to another task once it has not been
// shown for AliasExpiry.
type Alias struct {
	Task int
	// Entry is 0 in the alias of a task.
	Entry int
}

// AliasExpiry is how long a task's alias is kept without being shown
// or used before its number can go to another task.
const AliasExpiry = 7 * 24 * time.Hour

// aliasTouch limits how often showing an alias writes its shown time,
// so that a status line calling show every few seconds does not write every
// time.
const aliasTouch = time.Hour

// ErrUnknownAlias is returned for an alias that no task or time entry
// has.
var ErrUnknownAlias = errors.New("unknown alias")

func (s Alias) String() string {
	if s.Entry == 0 {
		return "@" + strconv.Itoa(s.Task)
	}
	return fmt.Sprintf("@%d-%d", s.Task, s.Entry)
}

// IsEntry reports whether it is the alias of a time entry.
func (s Alias) IsEntry() bool { return s.Entry != 0 }

// ParseAlias reads "@3" or "@3-2"; ok is false for anything else.
func ParseAlias(s string) (al Alias, ok bool) {
	rest, ok := strings.CutPrefix(s, "@")
	if !ok {
		return Alias{}, false
	}
	task, entry, hasEntry := strings.Cut(rest, "-")
	if al.Task, ok = aliasNumber(task); !ok {
		return Alias{}, false
	}
	if hasEntry {
		if al.Entry, ok = aliasNumber(entry); !ok {
			return Alias{}, false
		}
	}
	return al, true
}

func aliasNumber(s string) (int, bool) {
	if s == "" || len(s) > 9 {
		return 0, false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	n, _ := strconv.Atoi(s)
	return n, n > 0
}

// TaskAliases returns the alias of each task, numbering the tasks that
// have none in the order given. The IDs must be of tasks as returned by this
// package, with merges resolved.
func (d *DB) TaskAliases(taskIDs []string, now time.Time) (map[string]Alias, error) {
	res := make(map[string]Alias, len(taskIDs))
	err := d.d.Transaction(func(tx *gorm.DB) error {
		s := newAliases(tx, now)
		if err := s.load(taskIDs); err != nil {
			return err
		}
		for _, id := range taskIDs {
			n, err := s.task(id)
			if err != nil {
				return err
			}
			res[id] = Alias{Task: n}
		}
		return nil
	})
	return res, err
}

// EntryAliases returns the alias of each time entry, by time entry ID.
// Time entries without one are numbered in the order given, so pass them
// in chronological order; their tasks get aliases too. Time entries must
// be as returned by this package, with TaskID resolved through merges.
func (d *DB) EntryAliases(entries []TimeEntry, now time.Time) (map[string]Alias, error) {
	res := make(map[string]Alias, len(entries))
	err := d.d.Transaction(func(tx *gorm.DB) error {
		s := newAliases(tx, now)
		ids := make([]string, len(entries))
		for i, e := range entries {
			ids[i] = e.TaskID
		}
		if err := s.load(ids); err != nil {
			return err
		}
		for i := range entries {
			al, err := s.entry(&entries[i])
			if err != nil {
				return err
			}
			res[entries[i].ID] = al
		}
		return nil
	})
	return res, err
}

// ResolveAlias returns the task an alias refers to, and for the
// alias of a time entry that time entry too, deleted or not. A task
// merged into another resolves to that one. It returns ErrUnknownAlias
// when no task or time entry has the alias.
func (d *DB) ResolveAlias(al Alias, now time.Time) (*TaskInfo, *TimeEntry, error) {
	var task *TaskInfo
	var entry *TimeEntry
	err := d.d.Transaction(func(tx *gorm.DB) error {
		s := newAliases(tx, now)
		taskRow, err := s.get(al.Task, 0)
		if err != nil {
			return err
		}
		if err := s.touch(taskRow); err != nil {
			return err
		}
		taskID := taskRow.TargetID
		if al.IsEntry() {
			row, err := s.get(al.Task, al.Entry)
			if err != nil {
				return err
			}
			e, err := getTimeEntry(tx, row.TargetID)
			if err != nil {
				return err
			}
			entries := []TimeEntry{*e}
			if err := resolveEntries(tx, entries); err != nil {
				return err
			}
			entry = &entries[0]
			taskID = entry.TaskID
		}
		task, err = loadTaskInfo(tx, taskID)
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	return task, entry, nil
}

// aliases numbers tasks and time entries within one transaction. It
// writes the local-only aliases table directly, without ops: aliases are
// never synced.
type aliases struct {
	tx  *gorm.DB
	now time.Time
	// tasks caches the numbers of the tasks seen so far.
	tasks    map[string]int
	released bool
}

func newAliases(tx *gorm.DB, now time.Time) *aliases {
	return &aliases{tx: tx, now: dbTime(now), tasks: map[string]int{}}
}

func (s *aliases) get(task, entry int) (*StoredAlias, error) {
	al := Alias{Task: task, Entry: entry}
	var row StoredAlias
	err := s.tx.Where("task_number = ? AND entry_number = ?", task, entry).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("%w %s", ErrUnknownAlias, al)
	}
	if err != nil {
		return nil, fmt.Errorf("reading alias %s: %w", al, err)
	}
	return &row, nil
}

// load reads the existing aliases of the tasks and marks them shown, so
// none of them expires while the others are numbered.
func (s *aliases) load(taskIDs []string) error {
	var rows []StoredAlias
	if err := s.tx.Where("entry_number = 0 AND target_id IN ?", taskIDs).Find(&rows).Error; err != nil {
		return fmt.Errorf("reading aliases: %w", err)
	}
	for i := range rows {
		if err := s.touch(&rows[i]); err != nil {
			return err
		}
		s.tasks[rows[i].TargetID] = rows[i].TaskNumber
	}
	return nil
}

func (s *aliases) touch(row *StoredAlias) error {
	if s.now.Sub(row.ShownAt) < aliasTouch {
		return nil
	}
	err := s.tx.Model(&StoredAlias{}).Where("task_number = ? AND entry_number = 0", row.TaskNumber).
		Update("shown_at", s.now).Error
	if err != nil {
		return fmt.Errorf("updating alias @%d: %w", row.TaskNumber, err)
	}
	row.ShownAt = s.now
	return nil
}

// task returns the task's alias number, giving it the lowest free one
// if it has none.
func (s *aliases) task(taskID string) (int, error) {
	if n, ok := s.tasks[taskID]; ok {
		return n, nil
	}
	if err := s.load([]string{taskID}); err != nil {
		return 0, err
	}
	if n, ok := s.tasks[taskID]; ok {
		return n, nil
	}
	if err := s.release(); err != nil {
		return 0, err
	}
	var numbers []int
	err := s.tx.Model(&StoredAlias{}).Where("entry_number = 0").Order("task_number").
		Pluck("task_number", &numbers).Error
	if err != nil {
		return 0, fmt.Errorf("reading aliases: %w", err)
	}
	n := 1
	for _, used := range numbers {
		if used != n {
			break
		}
		n++
	}
	// rows of time entries left without their task's row, which should not
	// exist, must not be taken over by another task
	if err := s.tx.Where("task_number = ?", n).Delete(&StoredAlias{}).Error; err != nil {
		return 0, fmt.Errorf("freeing alias @%d: %w", n, err)
	}
	row := StoredAlias{TaskNumber: n, TargetID: taskID, ShownAt: s.now}
	if err := s.tx.Create(&row).Error; err != nil {
		return 0, fmt.Errorf("creating alias @%d: %w", n, err)
	}
	s.tasks[taskID] = n
	return n, nil
}

// release frees the numbers of task aliases not shown for
// AliasExpiry, together with the aliases of their time entries.
func (s *aliases) release() error {
	if s.released {
		return nil
	}
	s.released = true
	expired := s.tx.Model(&StoredAlias{}).Select("task_number").
		Where("entry_number = 0 AND shown_at < ?", s.now.Add(-AliasExpiry))
	if err := s.tx.Where("task_number IN (?)", expired).Delete(&StoredAlias{}).Error; err != nil {
		return fmt.Errorf("deleting expired aliases: %w", err)
	}
	return nil
}

// entry returns the time entry's alias, numbering it after the other
// time entries of its task if it has none. A time entry numbered under
// another task's alias, because it was moved or its task was merged, is
// numbered again.
func (s *aliases) entry(e *TimeEntry) (Alias, error) {
	tn, err := s.task(e.TaskID)
	if err != nil {
		return Alias{}, err
	}
	var row StoredAlias
	err = s.tx.Where("target_id = ? AND entry_number > 0", e.ID).Take(&row).Error
	switch {
	case err == nil && row.TaskNumber == tn:
		return Alias{Task: tn, Entry: row.EntryNumber}, nil
	case err == nil:
		if err := s.tx.Where("target_id = ?", e.ID).Delete(&StoredAlias{}).Error; err != nil {
			return Alias{}, fmt.Errorf("deleting alias of time entry %s: %w", e.ID, err)
		}
	case !errors.Is(err, gorm.ErrRecordNotFound):
		return Alias{}, fmt.Errorf("reading alias of time entry %s: %w", e.ID, err)
	}
	var last int
	err = s.tx.Model(&StoredAlias{}).Where("task_number = ?", tn).
		Select("COALESCE(MAX(entry_number), 0)").Scan(&last).Error
	if err != nil {
		return Alias{}, fmt.Errorf("reading aliases of task @%d: %w", tn, err)
	}
	row = StoredAlias{TaskNumber: tn, EntryNumber: last + 1, TargetID: e.ID}
	if err := s.tx.Create(&row).Error; err != nil {
		return Alias{}, fmt.Errorf("creating alias of time entry %s: %w", e.ID, err)
	}
	return Alias{Task: tn, Entry: row.EntryNumber}, nil
}
