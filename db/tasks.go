package db

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/XANi/timelord/normalize"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// TaskInfo is a task as the user sees it: tasks merged into it are resolved,
// and every field is the oldest non-empty value among them
// (doc/data-model.md#duplicate-tasks).
type TaskInfo struct {
	Task
	// Tags in display spelling, sorted by normalized form.
	Tags []Tag
	// Dependencies are the IDs of the tasks it waits for, sorted.
	Dependencies []string
	// MergedIDs are the tasks merged into this one, oldest first.
	MergedIDs []string
	// HasTimeEntries is false while nobody has spent time on the task.
	HasTimeEntries bool
}

// DisplayStatus is the status shown to the user: StatusNew for an open task
// without time entries.
func (t *TaskInfo) DisplayStatus() Status {
	if t.Status == StatusOpen && !t.HasTimeEntries {
		return StatusNew
	}
	return t.Status
}

// TagNames returns the tags in display spelling.
func (t *TaskInfo) TagNames() []string {
	names := make([]string, len(t.Tags))
	for i, tag := range t.Tags {
		names[i] = tag.Name
	}
	return names
}

// mergedField is a task field that follows "oldest non-empty wins" when
// duplicates are merged. The schedule is one field of two columns, so a date
// from one task is never combined with a time from another.
type mergedField struct {
	empty func(t *Task) bool
	copy  func(dst, src *Task)
	clear func() map[string]any
}

var (
	fieldComment = mergedField{
		empty: func(t *Task) bool { return t.Comment == "" },
		copy:  func(dst, src *Task) { dst.Comment = src.Comment },
		clear: func() map[string]any { return map[string]any{"comment": ""} },
	}
	fieldSchedule = mergedField{
		empty: func(t *Task) bool { return t.ScheduledDate == nil && t.ScheduledTime == nil },
		copy: func(dst, src *Task) {
			dst.ScheduledDate, dst.ScheduledTime = src.ScheduledDate, src.ScheduledTime
		},
		clear: func() map[string]any { return map[string]any{"scheduled_date": nil, "scheduled_time": nil} },
	}
	fieldWaitingUntil = mergedField{
		empty: func(t *Task) bool { return t.WaitingUntil == nil },
		copy:  func(dst, src *Task) { dst.WaitingUntil = src.WaitingUntil },
		clear: func() map[string]any { return map[string]any{"waiting_until": nil} },
	}
	fieldDeadline = mergedField{
		empty: func(t *Task) bool { return t.Deadline == nil },
		copy:  func(dst, src *Task) { dst.Deadline = src.Deadline },
		clear: func() map[string]any { return map[string]any{"deadline": nil} },
	}
	// name and status are never empty, so they always come from the task
	// the others were merged into; dependencies are handled separately
	mergedFields = []mergedField{fieldComment, fieldSchedule, fieldWaitingUntil, fieldDeadline}
)

func taskFields(t *Task) map[string]any {
	return map[string]any{
		"name":           t.Name,
		"comment":        t.Comment,
		"status":         t.Status,
		"scheduled_date": nullable(t.ScheduledDate),
		"scheduled_time": nullable(t.ScheduledTime),
		"waiting_until":  nullable(t.WaitingUntil),
		"deadline":       nullable(t.Deadline),
		"deleted":        t.Deleted,
		"merged_into":    nullable(t.MergedInto),
	}
}

// --- reading ---

func getTask(tx *gorm.DB, id string) (*Task, error) {
	var t Task
	err := tx.Where("id = ?", id).Take(&t).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, notFound(EntityTask, id)
	}
	if err != nil {
		return nil, fmt.Errorf("reading task %s: %w", id, err)
	}
	return &t, nil
}

// maxMergeDepth guards against merge loops in corrupted data.
const maxMergeDepth = 1000

// resolveTask follows merged_into to the task shown to the user.
func resolveTask(tx *gorm.DB, id string) (*Task, error) {
	t, err := getTask(tx, id)
	if err != nil {
		return nil, err
	}
	for i := 0; t.MergedInto != nil && i < maxMergeDepth; i++ {
		next, err := getTask(tx, *t.MergedInto)
		if errors.Is(err, ErrNotFound) {
			break // target not imported yet
		}
		if err != nil {
			return nil, err
		}
		t = next
	}
	return t, nil
}

// mergeGroup returns the task and every task merged into it, directly or
// through others, oldest first.
func mergeGroup(tx *gorm.DB, rootID string) ([]Task, error) {
	var group []Task
	err := tx.Raw(`WITH RECURSIVE grp(id) AS (
			SELECT ? UNION SELECT tasks.id FROM tasks JOIN grp ON tasks.merged_into = grp.id
		) SELECT * FROM tasks WHERE id IN (SELECT id FROM grp) ORDER BY id`, rootID).Scan(&group).Error
	if err != nil {
		return nil, fmt.Errorf("reading merged tasks of %s: %w", rootID, err)
	}
	return group, nil
}

func groupIDs(group []Task) []string {
	ids := make([]string, len(group))
	for i, t := range group {
		ids[i] = t.ID
	}
	return ids
}

// mergeResolver maps merged tasks to the task they were merged into.
type mergeResolver map[string]string

func loadMerges(tx *gorm.DB) (mergeResolver, error) {
	var rows []Task
	if err := tx.Select("id", "merged_into").Where("merged_into IS NOT NULL").Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("reading merged tasks: %w", err)
	}
	r := make(mergeResolver, len(rows))
	for _, t := range rows {
		r[t.ID] = *t.MergedInto
	}
	return r, nil
}

func (r mergeResolver) root(id string) string {
	for i := 0; i < maxMergeDepth; i++ {
		next, ok := r[id]
		if !ok {
			return id
		}
		id = next
	}
	return id
}

func taskTags(tx *gorm.DB, taskID string) ([]Tag, error) {
	var tags []Tag
	err := tx.Raw(`SELECT tags.* FROM tags JOIN task_tags ON task_tags.tag_id = tags.id
		WHERE task_tags.task_id = ? AND task_tags.deleted = ?`, taskID, false).Scan(&tags).Error
	if err != nil {
		return nil, fmt.Errorf("reading tags of task %s: %w", taskID, err)
	}
	sortTags(tags)
	return tags, nil
}

func tagSortKey(t Tag) string {
	if n, err := normalize.Tag(t.Name); err == nil {
		return n
	}
	return t.Name
}

func sortTags(tags []Tag) {
	slices.SortFunc(tags, func(a, b Tag) int { return cmp.Compare(tagSortKey(a), tagSortKey(b)) })
}

// groupDependencies returns the dependencies of a merge group: the set of
// the oldest task that has any, resolved through merges. A dependency on the
// group itself, left over from two tasks being merged, is ignored and does not
// count as having one.
func groupDependencies(tx *gorm.DB, group []Task, merges mergeResolver, rootID string) ([]string, error) {
	for _, t := range group {
		var deps []string
		err := tx.Model(&TaskDependency{}).Where("task_id = ? AND deleted = ?", t.ID, false).
			Pluck("depends_on", &deps).Error
		if err != nil {
			return nil, fmt.Errorf("reading dependencies of task %s: %w", t.ID, err)
		}
		set := map[string]bool{}
		for _, dep := range deps {
			if r := merges.root(dep); r != rootID {
				set[r] = true
			}
		}
		if len(set) > 0 {
			return slices.Sorted(maps.Keys(set)), nil
		}
	}
	return nil, nil
}

func loadTaskInfo(tx *gorm.DB, id string) (*TaskInfo, error) {
	root, err := resolveTask(tx, id)
	if err != nil {
		return nil, err
	}
	group, err := mergeGroup(tx, root.ID)
	if err != nil {
		return nil, err
	}
	info := &TaskInfo{Task: *root}
	for _, f := range mergedFields {
		for i := range group {
			if !f.empty(&group[i]) {
				f.copy(&info.Task, &group[i])
				break
			}
		}
	}
	for _, t := range group {
		if t.ID != root.ID {
			info.MergedIDs = append(info.MergedIDs, t.ID)
		}
	}
	if info.Tags, err = taskTags(tx, root.ID); err != nil {
		return nil, err
	}
	merges, err := loadMerges(tx)
	if err != nil {
		return nil, err
	}
	if info.Dependencies, err = groupDependencies(tx, group, merges, root.ID); err != nil {
		return nil, err
	}
	var n int64
	err = tx.Model(&TimeEntry{}).Where("task_id IN ? AND deleted = ?", groupIDs(group), false).Count(&n).Error
	if err != nil {
		return nil, fmt.Errorf("counting time entries of task %s: %w", root.ID, err)
	}
	info.HasTimeEntries = n > 0
	return info, nil
}

// GetTask returns a task by ID. The ID of a merged task returns the task it
// was merged into.
func (d *DB) GetTask(id string) (*TaskInfo, error) {
	return loadTaskInfo(d.d, id)
}

type TaskFilter struct {
	IncludeDone    bool
	IncludeDeleted bool
	// Autocomplete keeps only the tasks autocomplete offers at Now: no done
	// or deleted tasks, scheduled and waiting tasks only once they are ready
	// (doc/data-model.md#status).
	Autocomplete bool
	// Now is the current time for Autocomplete; zero means time.Now().
	Now time.Time
}

// ListTasks returns tasks sorted by normalized name. Tasks merged into
// another are not listed separately.
func (d *DB) ListTasks(f TaskFilter) ([]*TaskInfo, error) {
	q := d.d.Where("merged_into IS NULL")
	if !f.IncludeDone || f.Autocomplete {
		q = q.Where("status <> ?", StatusDone)
	}
	if !f.IncludeDeleted || f.Autocomplete {
		q = q.Where("deleted = ?", false)
	}
	var roots []Task
	if err := q.Order("normalized_name, id").Find(&roots).Error; err != nil {
		return nil, fmt.Errorf("listing tasks: %w", err)
	}
	now := f.Now
	if now.IsZero() {
		now = time.Now()
	}
	tasks := make([]*TaskInfo, 0, len(roots))
	for _, r := range roots {
		info, err := loadTaskInfo(d.d, r.ID)
		if err != nil {
			return nil, err
		}
		if f.Autocomplete {
			ok, err := inAutocomplete(d.d, info, now)
			if err != nil {
				return nil, err
			}
			if !ok {
				continue
			}
		}
		tasks = append(tasks, info)
	}
	return tasks, nil
}

// inAutocomplete applies the visibility rules of doc/data-model.md#status.
func inAutocomplete(tx *gorm.DB, t *TaskInfo, now time.Time) (bool, error) {
	if t.Deleted || t.Status == StatusDone {
		return false, nil
	}
	switch t.Status {
	case StatusScheduled:
		// day granularity: the scheduled time does not matter here
		return t.ScheduledDate == nil || t.ScheduledDate.Reached(now), nil
	case StatusWaiting:
		if t.WaitingUntil != nil && !t.WaitingUntil.Reached(now) {
			return false, nil
		}
		for _, id := range t.Dependencies {
			dep, err := resolveTask(tx, id)
			if errors.Is(err, ErrNotFound) {
				continue // not imported yet, does not block
			}
			if err != nil {
				return false, err
			}
			// done or deleted (cancelled) dependencies no longer block
			if !dep.Deleted && dep.Status != StatusDone {
				return false, nil
			}
		}
	}
	return true, nil
}

// ListTags returns the tags used by at least one task, in display spelling.
func (d *DB) ListTags() ([]Tag, error) {
	var tags []Tag
	err := d.d.Raw(`SELECT * FROM tags WHERE id IN
		(SELECT tag_id FROM task_tags WHERE deleted = ?)`, false).Scan(&tags).Error
	if err != nil {
		return nil, fmt.Errorf("listing tags: %w", err)
	}
	sortTags(tags)
	return tags, nil
}

// --- finding and creating ---

type parsedTag struct{ display, norm string }

func parseTag(tag string) (parsedTag, error) {
	display, err := normalize.DisplayTag(tag)
	if err != nil {
		return parsedTag{}, err
	}
	norm, err := normalize.Tag(tag)
	if err != nil {
		return parsedTag{}, err
	}
	return parsedTag{display: display, norm: norm}, nil
}

// parseTags normalizes tags and drops repeats, keeping the first spelling.
func parseTags(tags []string) ([]parsedTag, error) {
	var out []parsedTag
	seen := map[string]bool{}
	for _, raw := range tags {
		t, err := parseTag(raw)
		if err != nil {
			return nil, err
		}
		if !seen[t.norm] {
			seen[t.norm] = true
			out = append(out, t)
		}
	}
	return out, nil
}

// FindResult tells what FindOrCreateTask did, so the interface can tell the
// user (doc/cli.md#messages).
type FindResult struct {
	Task *TaskInfo
	// Created is true when no existing task was used and a new one was
	// created.
	Created bool
	// SpellingDiffers is true when an existing task was used whose stored
	// name or tags are spelled differently than the input.
	SpellingDiffers bool
	// Skipped is set when a new task was created although a done or deleted
	// task with the same name and tags exists (the newest such task).
	Skipped *Task
	// SkippedDays are the days of Skipped when it is done and was not used
	// because the time entry falls outside them (AddTimeEntry only).
	SkippedDays *DayRange
	// NewTags are the tags, in display spelling, that no task had before.
	NewTags []string
}

// FindOrCreateTask returns the active task (not done, not deleted) with this
// name and tags, or creates one (doc/data-model.md#starting-a-time-entry).
// The interface must apply normalize.FixTagTypos to user input first.
func (d *DB) FindOrCreateTask(name string, tags []string) (*FindResult, error) {
	var res *FindResult
	err := d.write(func(w *writer) error {
		var err error
		res, err = w.findOrCreate(name, tags)
		return err
	})
	return res, err
}

func (w *writer) findOrCreate(name string, rawTags []string) (*FindResult, error) {
	in, candidates, err := w.sameIdentity(name, rawTags)
	if err != nil {
		return nil, err
	}
	res := &FindResult{}
	for i := range candidates {
		c := &candidates[i]
		if c.Deleted || c.Status == StatusDone {
			res.Skipped = c
			continue
		}
		return w.useTask(in, c.ID)
	}
	return w.createTask(in, res)
}

// findForPast returns the task for a finished time entry from start to end
// (doc/data-model.md#adding-past-time): the newest task with this name and
// tags, done ones included, whose days overlap the days of the time entry,
// else the active task, else a new one.
func (w *writer) findForPast(name string, rawTags []string, start, end time.Time, days Days) (*FindResult, error) {
	in, candidates, err := w.sameIdentity(name, rawTags)
	if err != nil {
		return nil, err
	}
	entryDays := days.Range(start, end)
	res := &FindResult{}
	var match, active *Task
	for i := range candidates {
		c := &candidates[i]
		if c.Deleted {
			res.Skipped, res.SkippedDays = c, nil
			continue
		}
		taskDays, err := w.taskDays(c, days)
		if err != nil {
			return nil, err
		}
		if c.Status != StatusDone {
			active = cmp.Or(active, c) // the oldest, which a merge would keep
		} else {
			res.Skipped, res.SkippedDays = c, &taskDays
		}
		if taskDays.Overlaps(entryDays) {
			match = c // candidates are oldest first, so the newest wins
		}
	}
	if match = cmp.Or(match, active); match != nil {
		return w.useTask(in, match.ID)
	}
	return w.createTask(in, res)
}

// taskDays returns the days a task spans: from the day it was created, or of
// its first time entry if that is earlier, to the day of its last time entry
// (the day it was created when it has none). Creation never moves the end:
// a task created today for time added to yesterday ends yesterday. The
// range of an active task, or of one with a running time entry, has no end.
func (w *writer) taskDays(root *Task, days Days) (DayRange, error) {
	created := days.Of(createdAt(root))
	group, err := mergeGroup(w.tx, root.ID)
	if err != nil {
		return DayRange{}, err
	}
	var entries []TimeEntry
	err = w.tx.Select("start_at", "end_at").
		Where("task_id IN ? AND deleted = ?", groupIDs(group), false).Find(&entries).Error
	if err != nil {
		return DayRange{}, fmt.Errorf("reading time entries of task %s: %w", root.ID, err)
	}
	r := DayRange{First: created, Last: created}
	for i, e := range entries {
		er := DayRange{First: days.Of(e.Start), Last: maxDate}
		if e.End != nil {
			er = days.Range(e.Start, *e.End)
		}
		if i == 0 {
			r.Last = er.Last
		}
		r = r.extend(er)
	}
	if root.Status != StatusDone {
		r.Last = maxDate
	}
	return r, nil
}

// createdAt returns when a task was created: the time in its UUIDv7 ID,
// which, unlike the created_at column, is the same on every instance.
func createdAt(t *Task) time.Time {
	if id, err := uuid.Parse(t.ID); err == nil && id.Version() == 7 {
		return time.Unix(id.Time().UnixTime())
	}
	return t.CreatedAt
}

// taskInput is a task name and tags as typed, with their normalized forms.
type taskInput struct {
	display, norm string
	tags          []parsedTag
	key           string
}

// sameIdentity normalizes the input and returns the tasks with its identity,
// oldest first. Merged tasks are represented by the task they were merged
// into, so they are not returned.
func (w *writer) sameIdentity(name string, rawTags []string) (*taskInput, []Task, error) {
	in := &taskInput{display: normalize.DisplayName(name), norm: normalize.Name(name)}
	if in.norm == "" {
		return nil, nil, ErrEmptyName
	}
	var err error
	if in.tags, err = parseTags(rawTags); err != nil {
		return nil, nil, err
	}
	norms := make([]string, len(in.tags))
	for i, t := range in.tags {
		norms[i] = t.norm
	}
	in.key = identityKey(in.norm, norms)
	var candidates []Task
	if err := w.tx.Where("identity_key = ? AND merged_into IS NULL", in.key).Order("id").Find(&candidates).Error; err != nil {
		return nil, nil, fmt.Errorf("looking up task: %w", err)
	}
	return in, candidates, nil
}

// useTask returns the result of matching the input to an existing task.
func (w *writer) useTask(in *taskInput, id string) (*FindResult, error) {
	info, err := loadTaskInfo(w.tx, id)
	if err != nil {
		return nil, err
	}
	return &FindResult{
		Task:            info,
		SpellingDiffers: info.Name != in.display || !sameTagSpelling(info.Tags, in.tags),
	}, nil
}

// createTask creates a task with the input's spelling and fills in res.
func (w *writer) createTask(in *taskInput, res *FindResult) (*FindResult, error) {
	t := &Task{ID: newID(), Name: in.display, Status: StatusOpen, NormalizedName: in.norm, IdentityKey: in.key}
	if err := w.create(EntityTask, t.ID, t, taskFields(t)); err != nil {
		return nil, err
	}
	for _, tag := range in.tags {
		isNew, err := w.addTag(t.ID, tag)
		if err != nil {
			return nil, err
		}
		if isNew {
			res.NewTags = append(res.NewTags, tag.display)
		}
	}
	res.Created = true
	var err error
	res.Task, err = loadTaskInfo(w.tx, t.ID)
	return res, err
}

func sameTagSpelling(stored []Tag, input []parsedTag) bool {
	spelling := map[string]string{}
	for _, t := range stored {
		spelling[tagSortKey(t)] = t.Name
	}
	for _, t := range input {
		if spelling[t.norm] != t.display {
			return false
		}
	}
	return true
}

// addTag adds a tag to a task, creating the tag if needed. isNew reports
// whether no task had the tag before.
func (w *writer) addTag(taskID string, tag parsedTag) (isNew bool, err error) {
	id := tagID(tag.norm)
	var existing Tag
	err = w.tx.Where("id = ?", id).Take(&existing).Error
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		t := &Tag{ID: id, Name: tag.display}
		if err := w.create(EntityTag, id, t, map[string]any{"name": t.Name}); err != nil {
			return false, err
		}
	case err != nil:
		return false, fmt.Errorf("reading tag %s: %w", id, err)
	}
	var n int64
	if err := w.tx.Model(&TaskTag{}).Where("tag_id = ? AND deleted = ?", id, false).Count(&n).Error; err != nil {
		return false, fmt.Errorf("counting uses of tag %s: %w", id, err)
	}
	return n == 0, w.setTaskTag(taskID, id, false)
}

func (w *writer) setTaskTag(taskID, tagID string, deleted bool) error {
	id := taskTagID(taskID, tagID)
	var tt TaskTag
	err := w.tx.Where("id = ?", id).Take(&tt).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		if deleted {
			return nil
		}
		tt = TaskTag{ID: id, TaskID: taskID, TagID: tagID}
		return w.create(EntityTaskTag, id, &tt, map[string]any{"task_id": taskID, "tag_id": tagID, "deleted": false})
	}
	if err != nil {
		return fmt.Errorf("reading task tag %s: %w", id, err)
	}
	if tt.Deleted == deleted {
		return nil
	}
	return w.update(EntityTaskTag, id, map[string]any{"deleted": deleted}, nil)
}

// recomputeIdentity updates the local identity key after a rename or a tag
// change.
func (w *writer) recomputeIdentity(taskID string) error {
	t, err := getTask(w.tx, taskID)
	if err != nil {
		return err
	}
	tags, err := taskTags(w.tx, taskID)
	if err != nil {
		return err
	}
	norms := make([]string, len(tags))
	for i, tag := range tags {
		norms[i] = tagSortKey(tag)
	}
	if key := identityKey(t.NormalizedName, norms); key != t.IdentityKey {
		return w.update(EntityTask, taskID, nil, map[string]any{"identity_key": key})
	}
	return nil
}

// checkDuplicates merges the task with other active tasks of the same
// identity, or returns MergeRequiredError unless allowMerge is set.
func (w *writer) checkDuplicates(taskID string, allowMerge bool) error {
	t, err := getTask(w.tx, taskID)
	if err != nil {
		return err
	}
	if t.Deleted || t.Status == StatusDone || t.MergedInto != nil {
		return nil
	}
	var dups []Task
	err = w.tx.Where("identity_key = ? AND merged_into IS NULL AND deleted = ? AND status <> ? AND id <> ?",
		t.IdentityKey, false, StatusDone, t.ID).Order("id").Find(&dups).Error
	if err != nil {
		return fmt.Errorf("looking up duplicates of task %s: %w", t.ID, err)
	}
	if len(dups) == 0 {
		return nil
	}
	if !allowMerge {
		return &MergeRequiredError{TaskID: t.ID, Target: dups[0]}
	}
	return w.merge(append(dups, *t))
}

// merge merges duplicate tasks into the oldest one. Fields are not copied:
// TaskInfo computes them from the whole group.
func (w *writer) merge(tasks []Task) error {
	slices.SortFunc(tasks, func(a, b Task) int { return cmp.Compare(a.ID, b.ID) })
	winner := tasks[0].ID
	for _, t := range tasks[1:] {
		if t.MergedInto != nil {
			continue
		}
		if err := w.update(EntityTask, t.ID, map[string]any{"merged_into": winner}, nil); err != nil {
			return err
		}
	}
	return nil
}

// --- editing ---

// editTask runs fn on the task the ID resolves to, in one transaction, and
// returns the task afterwards.
func (d *DB) editTask(id string, fn func(w *writer, root *Task) error) (*TaskInfo, error) {
	var info *TaskInfo
	err := d.write(func(w *writer) error {
		root, err := resolveTask(w.tx, id)
		if err != nil {
			return err
		}
		if err := fn(w, root); err != nil {
			return err
		}
		info, err = loadTaskInfo(w.tx, root.ID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return info, nil
}

// RenameTask renames a task. If that makes it a duplicate of another active
// task, it returns *MergeRequiredError unless allowMerge is set.
func (d *DB) RenameTask(id, name string, allowMerge bool) (*TaskInfo, error) {
	display, norm := normalize.DisplayName(name), normalize.Name(name)
	if norm == "" {
		return nil, ErrEmptyName
	}
	return d.editTask(id, func(w *writer, root *Task) error {
		if display == root.Name {
			return nil
		}
		if err := w.update(EntityTask, root.ID, map[string]any{"name": display},
			map[string]any{"normalized_name": norm}); err != nil {
			return err
		}
		if err := w.recomputeIdentity(root.ID); err != nil {
			return err
		}
		return w.checkDuplicates(root.ID, allowMerge)
	})
}

// AddTaskTags adds tags to a task and returns the tags no task had before.
// Merging works as in RenameTask.
func (d *DB) AddTaskTags(id string, tags []string, allowMerge bool) (*TaskInfo, []string, error) {
	parsed, err := parseTags(tags)
	if err != nil {
		return nil, nil, err
	}
	var newTags []string
	info, err := d.editTask(id, func(w *writer, root *Task) error {
		for _, tag := range parsed {
			isNew, err := w.addTag(root.ID, tag)
			if err != nil {
				return err
			}
			if isNew {
				newTags = append(newTags, tag.display)
			}
		}
		if err := w.recomputeIdentity(root.ID); err != nil {
			return err
		}
		return w.checkDuplicates(root.ID, allowMerge)
	})
	if err != nil {
		return nil, nil, err
	}
	return info, newTags, nil
}

// RemoveTaskTags removes tags from a task; tags it does not have are ignored.
// Merging works as in RenameTask.
func (d *DB) RemoveTaskTags(id string, tags []string, allowMerge bool) (*TaskInfo, error) {
	parsed, err := parseTags(tags)
	if err != nil {
		return nil, err
	}
	return d.editTask(id, func(w *writer, root *Task) error {
		for _, tag := range parsed {
			if err := w.setTaskTag(root.ID, tagID(tag.norm), true); err != nil {
				return err
			}
		}
		if err := w.recomputeIdentity(root.ID); err != nil {
			return err
		}
		return w.checkDuplicates(root.ID, allowMerge)
	})
}

// SetTaskStatus changes the status. Reopening a done task can make it a
// duplicate; merging works as in RenameTask.
func (d *DB) SetTaskStatus(id string, status Status, allowMerge bool) (*TaskInfo, error) {
	if _, err := ParseStatus(string(status)); err != nil {
		return nil, err
	}
	return d.editTask(id, func(w *writer, root *Task) error {
		if root.Status == status {
			return nil
		}
		if err := w.update(EntityTask, root.ID, map[string]any{"status": status}, nil); err != nil {
			return err
		}
		if root.Status == StatusDone {
			return w.checkDuplicates(root.ID, allowMerge)
		}
		return nil
	})
}

// DeleteTask marks a task deleted. It stays in reports and can be undeleted.
func (d *DB) DeleteTask(id string) (*TaskInfo, error) {
	return d.editTask(id, func(w *writer, root *Task) error {
		if root.Deleted {
			return nil
		}
		return w.update(EntityTask, root.ID, map[string]any{"deleted": true}, nil)
	})
}

// UndeleteTask reverts DeleteTask. Merging works as in RenameTask.
func (d *DB) UndeleteTask(id string, allowMerge bool) (*TaskInfo, error) {
	return d.editTask(id, func(w *writer, root *Task) error {
		if !root.Deleted {
			return nil
		}
		if err := w.update(EntityTask, root.ID, map[string]any{"deleted": false}, nil); err != nil {
			return err
		}
		return w.checkDuplicates(root.ID, allowMerge)
	})
}

// setMergedField writes a field to the task and empties it on the tasks
// merged into it, so the edit is what the user sees (doc/sync.md).
func (w *writer) setMergedField(root *Task, f mergedField, values map[string]any) error {
	if err := w.update(EntityTask, root.ID, values, nil); err != nil {
		return err
	}
	group, err := mergeGroup(w.tx, root.ID)
	if err != nil {
		return err
	}
	for i := range group {
		if t := &group[i]; t.ID != root.ID && !f.empty(t) {
			if err := w.update(EntityTask, t.ID, f.clear(), nil); err != nil {
				return err
			}
		}
	}
	return nil
}

// SetTaskComment sets the comment; empty removes it.
func (d *DB) SetTaskComment(id, comment string) (*TaskInfo, error) {
	return d.editTask(id, func(w *writer, root *Task) error {
		return w.setMergedField(root, fieldComment, map[string]any{"comment": strings.TrimSpace(comment)})
	})
}

// SetTaskSchedule sets the scheduled date and optional time; nil date
// removes the schedule.
func (d *DB) SetTaskSchedule(id string, date *Date, tod *TimeOfDay) (*TaskInfo, error) {
	if date == nil && tod != nil {
		return nil, ErrTimeWithoutDate
	}
	return d.editTask(id, func(w *writer, root *Task) error {
		return w.setMergedField(root, fieldSchedule,
			map[string]any{"scheduled_date": nullable(date), "scheduled_time": nullable(tod)})
	})
}

// SetTaskWaitingUntil sets the date a waiting task waits for; nil removes it.
func (d *DB) SetTaskWaitingUntil(id string, date *Date) (*TaskInfo, error) {
	return d.editTask(id, func(w *writer, root *Task) error {
		return w.setMergedField(root, fieldWaitingUntil, map[string]any{"waiting_until": nullable(date)})
	})
}

// SetTaskDeadline sets the deadline; nil removes it.
func (d *DB) SetTaskDeadline(id string, date *Date) (*TaskInfo, error) {
	return d.editTask(id, func(w *writer, root *Task) error {
		return w.setMergedField(root, fieldDeadline, map[string]any{"deadline": nullable(date)})
	})
}

// AddTaskDependency makes the task wait for another one. Dependency cycles
// are rejected.
func (d *DB) AddTaskDependency(id, dependsOn string) (*TaskInfo, error) {
	return d.editTask(id, func(w *writer, root *Task) error {
		dep, err := resolveTask(w.tx, dependsOn)
		if err != nil {
			return err
		}
		if dep.ID == root.ID {
			return ErrSelfDependency
		}
		cycle, err := w.waitsFor(dep.ID, root.ID)
		if err != nil {
			return err
		}
		if cycle {
			return ErrDependencyCycle
		}
		return w.modifyDependencies(root, func(set map[string]bool) { set[dep.ID] = true })
	})
}

// RemoveTaskDependency stops the task waiting for another one.
func (d *DB) RemoveTaskDependency(id, dependsOn string) (*TaskInfo, error) {
	return d.editTask(id, func(w *writer, root *Task) error {
		target := dependsOn
		if dep, err := resolveTask(w.tx, dependsOn); err == nil {
			target = dep.ID
		} else if !errors.Is(err, ErrNotFound) {
			return err
		}
		return w.modifyDependencies(root, func(set map[string]bool) { delete(set, target) })
	})
}

// waitsFor reports whether task from waits for target, directly or through
// other tasks.
func (w *writer) waitsFor(from, target string) (bool, error) {
	seen := map[string]bool{}
	queue := []string{from}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		if id == target {
			return true, nil
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		info, err := loadTaskInfo(w.tx, id)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return false, err
		}
		queue = append(queue, info.Dependencies...)
	}
	return false, nil
}

// modifyDependencies applies fn to the task's dependencies (as the user sees
// them) and writes the result to the task itself, emptying them on the tasks
// merged into it. Dependencies count as one field when merging.
func (w *writer) modifyDependencies(root *Task, fn func(set map[string]bool)) error {
	merges, err := loadMerges(w.tx)
	if err != nil {
		return err
	}
	group, err := mergeGroup(w.tx, root.ID)
	if err != nil {
		return err
	}
	current, err := groupDependencies(w.tx, group, merges, root.ID)
	if err != nil {
		return err
	}
	set := map[string]bool{}
	for _, id := range current {
		set[id] = true
	}
	fn(set)

	for _, t := range group {
		var rows []TaskDependency
		if err := w.tx.Where("task_id = ?", t.ID).Order("id").Find(&rows).Error; err != nil {
			return fmt.Errorf("reading dependencies of task %s: %w", t.ID, err)
		}
		linked := map[string]bool{}
		for _, row := range rows {
			target := merges.root(row.DependsOn)
			want := t.ID == root.ID && set[target] && !linked[target]
			if want {
				linked[target] = true
			}
			if row.Deleted != want {
				continue
			}
			if err := w.update(EntityTaskDependency, row.ID, map[string]any{"deleted": !want}, nil); err != nil {
				return err
			}
		}
		if t.ID != root.ID {
			continue
		}
		for _, target := range slices.Sorted(maps.Keys(set)) {
			if linked[target] {
				continue
			}
			row := &TaskDependency{ID: taskDependencyID(root.ID, target), TaskID: root.ID, DependsOn: target}
			if err := w.create(EntityTaskDependency, row.ID, row,
				map[string]any{"task_id": row.TaskID, "depends_on": row.DependsOn, "deleted": false}); err != nil {
				return err
			}
		}
	}
	return nil
}
