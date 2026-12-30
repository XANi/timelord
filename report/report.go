package report

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/XANi/timelord/db"
	"github.com/XANi/timelord/normalize"
)

// Report is the data of a report, for any output format
// (doc/reports.md#report-data).
type Report struct {
	Query Query
	// Days are the days the report covers, in order.
	Days []db.Date
	// Tasks are the selected tasks that have time in the report, sorted by
	// name.
	Tasks []*Task
	// Entries are the time entries of Tasks, cut to the report's bounds,
	// sorted by start.
	Entries []*Entry
	// Root holds the grouping hierarchy; without GroupBy it holds the tasks
	// directly. Its times are the grand totals.
	Root *Group
	// ByDay are the totals of each day.
	ByDay map[db.Date]Times
	// Daily lays the report out day by day: each day with time, in order.
	Daily []*Day
}

// Day is one day of the report: the tasks with time on it, grouped like
// the whole report. Its tasks are copies holding only the day's part of
// their time entries; their Info is shared with Report.Tasks. Root's times
// are the day's totals.
type Day struct {
	Date db.Date
	Root *Group
}

// Times are covered times, overlaps counted once
// (doc/reports.md#totals-and-overlapping-time-entries).
type Times struct {
	// Time is the time of tasks that are not deleted.
	Time time.Duration
	// Deleted is the time of deleted tasks, shown separately
	// (doc/reports.md#deleted-tasks).
	Deleted time.Duration
}

// Task is a task in a report.
type Task struct {
	Info *db.TaskInfo
	// Times has the task's covered time in Time, or in Deleted if the task
	// is deleted.
	Times
	// ByDay is the task's covered time on each day it has time.
	ByDay map[db.Date]time.Duration
	// Entries are the task's time entries in the report.
	Entries []*Entry
	// Overlap is true when two of its time entries overlap.
	Overlap bool
}

// Entry is a time entry cut to the report's bounds.
type Entry struct {
	ID         string
	Annotation string
	Task       *Task
	// Start and End are in the report's time zone. A running time entry
	// ends at the query's Now.
	Start, End time.Time
	Running    bool
	// Cut is true when the time entry starts before or ends after the
	// report's bounds, so only part of it is in the report.
	Cut bool
	// Overlap is the time it overlaps other time entries of the same task;
	// other tasks do not count.
	Overlap time.Duration
}

// Duration is how long the time entry ran within the report's bounds.
func (e *Entry) Duration() time.Duration { return e.End.Sub(e.Start) }

// Group is one level of the grouping hierarchy: the tasks with one tag, or
// without a tag of the level's prefix.
type Group struct {
	// Prefix is the level's normalized tag prefix; empty for the root.
	Prefix string
	// Tag is the group's tag in stored spelling; empty for the root and for
	// the group of tasks without a tag of Prefix.
	Tag string
	// Groups are the groups of the next level; Tasks are set instead on
	// the last level.
	Groups []*Group
	Tasks  []*Task
	Times
}

// Name is the group's heading: its tag, or "(no <prefix>)".
func (g *Group) Name() string {
	if g.Tag == "" && g.Prefix != "" {
		return "(no " + g.Prefix + ")"
	}
	return g.Tag
}

// HasDeleted reports whether the report has deleted tasks, and so needs a
// column for their time.
func (r *Report) HasDeleted() bool {
	return slices.ContainsFunc(r.Tasks, func(t *Task) bool { return t.Info.Deleted })
}

// Build runs the query on the database.
func Build(d *db.DB, q Query) (*Report, error) {
	if err := q.validate(); err != nil {
		return nil, err
	}
	include, err := parsePatterns(q.Include)
	if err != nil {
		return nil, err
	}
	exclude, err := parsePatterns(q.Exclude)
	if err != nil {
		return nil, err
	}
	prefixes, err := groupPrefixes(q.GroupBy)
	if err != nil {
		return nil, err
	}
	q.GroupBy = prefixes

	infos, err := d.ListTasks(db.TaskFilter{IncludeDone: true, IncludeDeleted: true})
	if err != nil {
		return nil, err
	}
	stored, err := d.ListTimeEntries(db.TimeEntryFilter{From: q.From, To: q.To})
	if err != nil {
		return nil, err
	}

	r := &Report{Query: q, ByDay: map[db.Date]Times{}}
	for day := q.Days.Of(q.From); !q.Days.Of(q.To.Add(-time.Nanosecond)).Before(day); day = day.AddDays(1) {
		r.Days = append(r.Days, day)
	}

	tasks := map[string]*Task{}
	for _, info := range infos {
		tags := normalizedTags(info)
		if len(include) > 0 && !matchAny(include, tags) {
			continue
		}
		if matchAny(exclude, tags) {
			continue
		}
		tasks[info.ID] = &Task{Info: info, ByDay: map[db.Date]time.Duration{}}
	}

	for _, e := range stored {
		s := r.cut(e)
		task := tasks[e.TaskID]
		if task == nil || !s.end.After(s.start) {
			continue
		}
		entry := &Entry{
			ID:         e.ID,
			Annotation: e.Annotation,
			Task:       task,
			Start:      s.start,
			End:        s.end,
			Running:    e.End == nil,
			Cut:        e.Start.Before(q.From) || e.End == nil && q.Now.After(q.To) || e.End != nil && e.End.After(q.To),
		}
		task.Entries = append(task.Entries, entry)
		r.Entries = append(r.Entries, entry)
	}
	for _, t := range tasks {
		if len(t.Entries) == 0 {
			continue
		}
		r.Tasks = append(r.Tasks, t)
		t.sum()
		for day, spans := range r.splitDays(t.Entries) {
			t.ByDay[day] = covered(spans)
		}
	}
	slices.SortFunc(r.Tasks, compareTasks)

	for day, spans := range r.splitDays(entriesOf(r.Tasks, false)) {
		times := r.ByDay[day]
		times.Time = covered(spans)
		r.ByDay[day] = times
	}
	for day, spans := range r.splitDays(entriesOf(r.Tasks, true)) {
		times := r.ByDay[day]
		times.Deleted = covered(spans)
		r.ByDay[day] = times
	}

	r.Root = &Group{}
	r.group(r.Root, r.Tasks, q.GroupBy)
	r.daily()
	return r, nil
}

// sum sets the task's times and overlaps from its time entries. Time
// entries only overlap other time entries of the same task.
func (t *Task) sum() {
	total := covered(entrySpans(t.Entries))
	if t.Info.Deleted {
		t.Deleted = total
	} else {
		t.Time = total
	}
	t.Overlap = false
	for _, e := range t.Entries {
		e.Overlap = overlap(e, t.Entries)
		t.Overlap = t.Overlap || e.Overlap > 0
	}
}

// daily fills r.Daily: for each day with time, the tasks with time on it,
// grouped like the whole report, with only that day's part of their time
// entries.
func (r *Report) daily() {
	days := r.Query.Days
	for _, date := range r.Days {
		start, end := days.Start(date), days.Start(date.AddDays(1))
		var tasks []*Task
		for _, t := range r.Tasks {
			dt := &Task{Info: t.Info, ByDay: map[db.Date]time.Duration{}}
			for _, e := range t.Entries {
				part := *e
				part.Task = dt
				part.Start, part.End = later(e.Start, start), earlier(e.End, end)
				if !part.End.After(part.Start) {
					continue
				}
				part.Cut = e.Cut || part.Start != e.Start || part.End != e.End
				dt.Entries = append(dt.Entries, &part)
			}
			if len(dt.Entries) == 0 {
				continue
			}
			dt.sum()
			dt.ByDay[date] = dt.Time + dt.Deleted
			tasks = append(tasks, dt)
		}
		if len(tasks) == 0 {
			continue
		}
		day := &Day{Date: date, Root: &Group{}}
		r.group(day.Root, tasks, r.Query.GroupBy)
		r.Daily = append(r.Daily, day)
	}
}

// cut returns the time entry's period within the report's bounds, in the
// report's time zone. It is empty when nothing of it is inside.
func (r *Report) cut(e db.TimeEntry) span {
	q := r.Query
	end := q.Now
	if e.End != nil {
		end = *e.End
	}
	start := later(e.Start, q.From)
	end = earlier(end, q.To)
	return span{start.In(q.Days.Location), end.In(q.Days.Location)}
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func earlier(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// overlap returns how much of e the other time entries overlap, overlaps
// among them counted once.
func overlap(e *Entry, others []*Entry) time.Duration {
	var parts []span
	for _, o := range others {
		if o.ID == e.ID {
			continue
		}
		start, end := later(o.Start, e.Start), earlier(o.End, e.End)
		if end.After(start) {
			parts = append(parts, span{start, end})
		}
	}
	return covered(parts)
}

// splitDays cuts the time entries at the day ends, giving each day's parts.
func (r *Report) splitDays(entries []*Entry) map[db.Date][]span {
	days := r.Query.Days
	out := map[db.Date][]span{}
	for _, e := range entries {
		start := e.Start
		for day := days.Of(start); start.Before(e.End); day = day.AddDays(1) {
			next := days.Start(day.AddDays(1))
			end := earlier(e.End, next)
			out[day] = append(out[day], span{start, end})
			start = end
		}
	}
	return out
}

// group fills g with the tasks, grouped by the prefixes in order.
func (r *Report) group(g *Group, tasks []*Task, prefixes []string) {
	g.Times = times(tasks)
	if len(prefixes) == 0 {
		g.Tasks = tasks
		return
	}
	prefix := prefixes[0]
	byTag := map[string]*Group{}
	var tagged []string
	tasksOf := map[string][]*Task{}
	var none []*Task
	for _, t := range tasks {
		found := false
		for _, tag := range t.Info.Tags {
			norm := normalizedTag(tag.Name)
			if p, _, ok := normalize.SplitTag(norm); !ok || p != prefix {
				continue
			}
			found = true
			if byTag[norm] == nil {
				byTag[norm] = &Group{Prefix: prefix, Tag: tag.Name}
				tagged = append(tagged, norm)
			}
			tasksOf[norm] = append(tasksOf[norm], t)
		}
		if !found {
			none = append(none, t)
		}
	}
	slices.Sort(tagged)
	for _, norm := range tagged {
		sub := byTag[norm]
		r.group(sub, tasksOf[norm], prefixes[1:])
		g.Groups = append(g.Groups, sub)
	}
	if len(none) > 0 {
		sub := &Group{Prefix: prefix}
		r.group(sub, none, prefixes[1:])
		g.Groups = append(g.Groups, sub)
	}
}

// times returns the covered times of the tasks together: a time entry in
// two of them, or time overlapping between them, counts once.
func times(tasks []*Task) Times {
	return Times{
		Time:    covered(entrySpans(entriesOf(tasks, false))),
		Deleted: covered(entrySpans(entriesOf(tasks, true))),
	}
}

// entriesOf returns the time entries of the deleted tasks, or of the others.
func entriesOf(tasks []*Task, deleted bool) []*Entry {
	var out []*Entry
	for _, t := range tasks {
		if t.Info.Deleted == deleted {
			out = append(out, t.Entries...)
		}
	}
	return out
}

func entrySpans(entries []*Entry) []span {
	spans := make([]span, len(entries))
	for i, e := range entries {
		spans[i] = span{e.Start, e.End}
	}
	return spans
}

func normalizedTag(tag string) string {
	norm, err := normalize.Tag(tag)
	if err != nil {
		return normalize.Name(tag) // stored before a rule change; never fails grouping
	}
	return norm
}

func normalizedTags(t *db.TaskInfo) []string {
	out := make([]string, len(t.Tags))
	for i, tag := range t.Tags {
		out[i] = normalizedTag(tag.Name)
	}
	return out
}

func compareTasks(a, b *Task) int {
	return cmp.Or(
		cmp.Compare(a.Info.NormalizedName, b.Info.NormalizedName),
		cmp.Compare(strings.Join(normalizedTags(a.Info), "\x00"), strings.Join(normalizedTags(b.Info), "\x00")),
		cmp.Compare(a.Info.ID, b.Info.ID),
	)
}
