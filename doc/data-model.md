# Data model and terminology

Status: **implemented** in `db/` and `normalize/`, except what depends on
sync ([sync.md](sync.md)).

Timelord is time tracking for **one person**, both for home use and as a small
contractor. This document is the authoritative definition of its terms and
data rules. Use the terms consistently in code, UI, CLI help and docs.

Related docs:
- [reports.md](reports.md): grouping, totals, days, deadlines,
- [cli.md](cli.md): command-line syntax and messages,
- [sync.md](sync.md): how data syncs between instances.

## Terms

| Term | Attaches to | What it is | Part of task identity |
|---|---|---|---|
| **task** | | A thing time is spent on: `installing server`. | (is the identity) |
| **tag** | task | Short classifier, `prefix:value` or a plain word: `client:a`, `ticket:1234`, `urgent`. | **yes** |
| **comment** | task | Free text about the task as a whole. | no |
| **status** | task | Where the task stands: new, open, stalled, scheduled, waiting, done. | no |
| **deadline** | task | Date by which the task should be done. | no |
| **time entry** | task | One period of time spent on a task: start and end. | no |
| **annotation** | time entry | Free text about what was done in that period: `replaced PSU`. | no |
| **alias** | task, time entry | Short local reference for typing on the command line: `@3` for a task, `@3-2` for one of its time entries. Differs between instances. | no |

Avoid synonyms:
- "note" and "description": use comment for a task, annotation for a time
  entry,
- "label" and "category": use tag,
- "shortcut", "short ID", "handle" and "reference" for `@3` and `@3-2`:
  use alias ("label" is already a tag synonym),
- "ticket" for a task: a ticket number is a tag (`ticket:1234`),
- "project" and "client" as entities: they are tag prefixes (`client:a`), not
  separate things,
- "interval", "session" and "log entry": use time entry.

## Task

- Has a **name**, a set of **tags**, a **comment**, a **status** with its
  extra fields, an optional **deadline** and a **deleted** flag.
- **Identity = normalized name + set of normalized tags** (see Duplicate
  tasks). The same name with different tags is a different task:
  `installing server` with `client:a` and `installing server` with `client:b`
  are two tasks. This is very common for contractors.

### Status

| Status | Meaning | Extra fields | In autocomplete |
|---|---|---|---|
| `new` | No time entries yet. | | yes |
| `open` | Being worked on. | | yes |
| `stalled` | Started, but not progressing. | | yes |
| `scheduled` | Planned to start on a date. | `scheduled_date`, optional `scheduled_time` | from the scheduled date |
| `waiting` | Can only be done after other tasks are finished and/or after a date. | dependencies (any number of tasks), `waiting_until` (date) | only when ready |
| `done` | Finished. Can be reopened by an explicit edit. | | no |

- **`new` is derived, not stored.** A task whose stored status is `open` and
  that has no time entries is shown as `new`. A task becomes `open` simply by
  getting its first time entry. Nothing has to be written for that, so it can
  never conflict under sync.
- **Scheduled.** The task is hidden from autocomplete until its scheduled
  date is reached. Autocomplete uses **day granularity**, because schedules
  rarely need to be accurate to the minute: a task scheduled for
  2026-12-01 15:00 shows up from 2026-12-01 00:00 local time. The
  configurable day end is not used for this. The time of day is ignored only
  by autocomplete; calendar reports use it (see
  [reports.md](reports.md#calendar)).
- **Waiting.** A task can wait for a date ("waiting for delivery"), for any
  number of other tasks ("after the previous tasks"), or both. The task is
  **ready** when every condition that is set holds:
  - every task it depends on is finished, meaning `done` or deleted. A
    deleted dependency was cancelled, so it no longer blocks,
  - `waiting_until` is empty, or that date has been reached.

  A task that is not ready is hidden from autocomplete. Readiness only
  controls visibility: the status stays `waiting` until the user changes it.
- Dependencies follow `merged_into`, so they still work when a task waited
  for is merged into another. A dependency that ends up pointing at the task
  itself, because the two tasks were merged, is ignored, and a task whose
  only dependencies are such leftovers counts as having none when merging.
- **Dependency cycles** (A waits for B, B waits for A) are rejected when
  entered locally. Sync can still create one, with each half set on a
  different machine. That is shown as a warning on both tasks, not fixed
  automatically.
- Extra fields, dependencies included, are kept when the status changes, but
  only count while the status matches. Switching back to `waiting` restores
  the previous conditions.
- **Starting time never reopens a `done` task.** Starting time with a done
  task's name and tags creates a new task instead, so work that repeats (the same task
  every month, started again from shell history) gets a fresh task each time.
  Done tasks never count as duplicates. Past time can still be added to a
  done task, which stays done (see Adding past time).
- **Starting time** on a `stalled` task sets it back to `open`. On `waiting`
  and `scheduled` tasks it does not change the status. See Starting a time
  entry.

### Deadline

- An optional date, independent of the status.
- `timelord deadlines` lists upcoming and overdue deadlines; see
  [reports.md](reports.md#deadlines).

### Dates

`scheduled_date`, `waiting_until` and `deadline` are calendar dates with no
time of day. A date is **reached** at 00:00 local time on that date. The
configurable day end (see [reports.md](reports.md#days)) is not used for
dates; it only decides how time entries are split into days in reports.

`scheduled_time` is an optional local time of day (wall clock, no time zone)
attached to `scheduled_date`:
- autocomplete ignores it and uses only the date,
- calendar reports place the scheduled task at that time; without a time, the
  task is an all-day item.

### Deleting a task

- Deleting only sets the task's `deleted` flag. Nothing is removed, and the
  task can be undeleted.
- Deleted tasks are hidden from autocomplete and task lists, and are excluded
  from duplicate detection. Starting time with a deleted task's name and tags
  creates a new task.
- Tasks waiting on a deleted task are no longer blocked by it.
- Reports still show deleted tasks with their time entries, in a distinct
  format and with their time in a separate column. The user can then decide
  whether the task was deleted too early and its time still counts, or was
  really cancelled. See [reports.md](reports.md#deleted-tasks).
- A deleted task keeps its status and all other fields.

## Tag

- Belongs to tasks only. Time entries have no tags; context that applies to a
  single period of time goes into an annotation.
- Written as `prefix:value` (`client:a`, `ticket:1234`) or as a plain word
  (`urgent`). The prefix is the part before the first `:`.
- **Rejected:** an empty prefix (`:a`) and an empty value (`client:`,
  `client: `), checked after normalization.
- Normalized like task names, plus whitespace around the first `:` is
  removed (see Normalization). Matching, deduplication and grouping use the
  normalized form; the UI shows the original spelling.
- **New tags are announced.** When input adds a tag that does not exist on
  any task yet, the user is told (`new tag "client:x"`). Autocomplete is the
  main defence against typos in existing tags; a wrong tag is fixed by
  editing the task.
- Billing is done with tags too: clients, rates and the like are tags
  (`client:a`, `rate:senior`) that reports can group and filter by. There are
  no billing fields in the database.

## Comment

- Free text on a task. Optional; empty means no comment.
- **Not part of task identity** and ignored when looking for duplicates.
- When duplicates are merged, the comment of the **oldest task with a
  non-empty comment** wins, like every other field (see Duplicate tasks).

## Time entry

- A period of time spent on exactly one task: `start`, `end` (empty while
  the timer is running). Stored in UTC.
- Has at most one annotation.
- **Running time entries.** The schema allows any number of time entries to
  run at once, so running two in parallel can become an option later. By
  default the app keeps one running: starting a time entry stops every
  running one at the new entry's start time. As timelord has one user, that
  includes time entries started on other machines.
- Two machines that were offline can each have started one. After sync, the
  rule in [sync.md](sync.md#derived-operations) keeps only the latest one
  running.
- **Overlapping time entries** are allowed and stored as they are. Reports
  count overlapping time once and highlight overlaps between time entries of
  the same task, so a forgotten timer can be noticed and corrected. See [reports.md](reports.md#totals-and-overlapping-time-entries).
- A time entry whose `end` is before its `start` is flagged in the UI and
  not "fixed" automatically. It can happen when the start and the end are
  edited on different machines.
- **Deleting a time entry** hides it everywhere, including reports. This is
  for removing mistakes. Unlike a task, a deleted time entry is not shown.

## Annotation

- Free text attached to one time entry: what was done in that period.
- **One per time entry**, stored as the time entry's `annotation` field.
  Empty means no annotation.
- If two machines edit the same annotation while offline, the later edit
  wins (last-writer-wins, like any other field).
- Not involved in task identity or deduplication. When tasks merge, time
  entries move to the surviving task and their annotations go with them.

## Alias

A short reference to a task or a time entry, so the command line can refer
to one without its name and tags: `timelord list` shows the aliases, then
`timelord start @3` or `timelord delete @3-2` uses them (see
[cli.md](cli.md#aliases)).

- **`@<n>`** is a task, **`@<n>-<m>`** one of its time entries. A task and
  its time entries share the task's number.
- **Local only.** Each instance numbers its own, in the `aliases` table,
  and they are never synced, so `@3` means different tasks on different
  instances. They are not part of any data and never appear in reports.
- **Numbered when first shown.** A task gets the lowest free number the
  first time any output shows it or one of its time entries; a time entry
  gets the next number of its task. A listing numbers them in the order it
  shows them, so a fresh `list` gives `@1`, `@2`, ... from the top.
- **Kept while used.** A task's alias stays the same while it is shown or
  used. After 7 days without either, its number, and its time entries'
  numbers with it, can go to another task. An unused alias keeps working
  until its number is actually needed.
- A time entry moved to another task, or whose task was merged into
  another, gets a new number under that task the next time it is shown. The
  old alias of a merged task resolves to the task it was merged into.
- A deleted time entry keeps its alias, so deleting it again is
  reported rather than hitting another time entry.
- Starting time with a task's alias is the same as typing its name and
  tags: the rules of Starting a time entry and Adding past time apply, so a
  done task's alias starts a new task.
- Showing an alias writes the local table, also in commands that do not
  otherwise write; the shown time is written at most once an hour per task.

## Normalization

Applies to task names and tags:

- trim leading and trailing whitespace,
- collapse inner whitespace runs to a single space,
- Unicode case-fold.

Tags of the form `prefix:value` additionally:

- split at the first `:`,
- trim whitespace from the beginning and end of the prefix and of the value,
- join back as `prefix:value`.

The **stored spelling** shown to the user is the same, minus case folding:
`  Client :  A  b ` is stored as `Client:A b`, and a task name is stored
trimmed and with inner whitespace collapsed.

Nothing else is removed. Whitespace inside the value is significant, apart
from being collapsed like everywhere else:

| Input | Normalized |
|---|---|
| `client: a ` | `client:a` |
| `Client :A` | `client:a` |
| `client: a b` | `client:a b` |
| `client: ab` | `client:ab` (not the same tag as the one above) |
| `client: a   b` | `client:a b` |

### Where normalization runs

Normalization is implemented **once**, in the `normalize` package (`Name`,
`Tag`, and `DisplayName`/`DisplayTag` for the stored spelling), and shared
by every caller. It is never re-implemented ad hoc. It runs
in these places:

1. **Storing and syncing.** It derives tag IDs and task identity keys when a
   task is created, renamed or re-tagged, when ops are imported, and when the
   database is rebuilt from the oplog.
2. **Matching user input to existing data.** This covers starting a time
   entry, adding tags to a task, and filtering by task name or tag in the CLI,
   web UI and reports. See Starting a time entry.
3. **Building the grouping hierarchy.** Each tag's prefix and value, and the
   prefixes listed in `group_by`, are normalized while the hierarchy is built
   (see [reports.md](reports.md#grouping-soft-hierarchy)). It is applied at
   that point, not taken from stored data, so grouping stays correct even for
   tags stored before a normalization rule change.

Changing the normalization rules changes derived tag IDs and identity keys.
That needs a migration which merges tags that now normalize the same and
recomputes identity keys, which may in turn merge tasks.

### Input typo correction (interface only)

Before normalization, input typed by the user in the CLI or web UI goes
through a typo filter for tags:

- a tag with no `:` but with a `;` has its first `;` replaced by `:`, so
  `project;a` becomes `project:a`,
- a doubled separator is made single: if the first `:` is directly followed
  by another `:`, the pair becomes one `:`, so `project::a` becomes
  `project:a`. Colons later in the value are left alone.

Rules:

- **Interface only.** It applies to what the user types, never to stored
  data, imported ops or grouping. Those only use normalization. A tag that
  somehow ends up stored with a `;` stays as it is.
- **Always reported.** The user is told what was corrected, so a deliberate
  `;` can be noticed and fixed.
- The corrected spelling is what gets stored if the tag is new.

## Starting a time entry

When the user starts tracking time with a task name and tags (CLI or web UI),
the input goes through these steps:

1. typo correction of the tags (interface only),
2. normalization of the name and the tags; empty prefixes or values are
   rejected,
3. lookup of an **active** task (not done, not deleted) by identity key,
   among tasks not merged into another (a merged task is represented by the
   task it was merged into),
4. if one is found, the new time entry goes to that task:
   - `stalled` becomes `open`, and the user is told,
   - `new`, `open`, `waiting` and `scheduled` keep their status,
5. if none is found, a new task is created with the spelling as entered, and
   new tags are announced. If a done or deleted task matched, the user is
   told that a new task was created instead,
6. every running time entry is stopped at the new start time, or at its
   own start if that is later (leaving it empty, which the CLI reports as
   `stopped ... after 0s`),
7. the new time entry is created, running.

If the existing task is stored with a different spelling than the user typed,
the user is told which task was used, with its stored spelling. The stored
spelling of the task and its tags is **not** changed by input; respelling is
an explicit rename. The exact CLI output is in [cli.md](cli.md#messages).

## Adding past time

Time that was not tracked when it was spent can be added afterwards
(`timelord start --from ... [--to ...]`, see [cli.md](cli.md#start)):

- **Start only** (`--from`): exactly like starting a time entry, at a past
  time. Running time entries are stopped at that time, a stalled task is
  reopened, and the new time entry keeps running. This is for "I switched to
  this task half an hour ago".
- **Start and end** (`--from` and `--to`): a finished time entry. Nothing
  else changes: running time entries keep running and the task's status
  stays as it is, done and stalled included. The task is chosen by its
  days (below).
- **Overlaps** with other time entries are allowed, as everywhere; the CLI
  lists them right away so a mistake can be fixed.
- The interface refuses times in the future and an end that is not after
  the start.

### Which task gets past time

Work that repeats gets a new task each time (see Status), so the same name
and tags can belong to several tasks, most of them done. A finished time
entry goes to the task that was current on its days:

1. **A task's days** run from the day it was created, or the day of its
   first time entry if that is earlier, to the day of its last time entry
   (the day it was created when it has none). Creation only moves the start:
   a task created today by adding time to yesterday ends yesterday. For an
   active task (not done), or one with a running time entry, they have no
   end. Days follow `day_end` and the time zone, as in reports (see
   [reports.md](reports.md#days)); a time entry ending exactly at the day end
   has no time on the next day. The creation time is the one in the task's
   UUIDv7 ID, which is the same on every instance.
2. Among the tasks with the same name and tags, not deleted, the **newest
   whose days overlap the days of the new time entry** gets it, done or not.
   Example: a task created on 2026-12-01 whose last time entry ended on
   2026-12-31 at 08:00 gets a time entry from 2026-12-31 12:00. Two tasks
   with overlapping days, as when two instances were out of sync for a few
   days, are both candidates; the newer one (higher ID) wins.
3. Otherwise the **active task** gets it, extending its days backwards. A new
   task would be its duplicate.
4. Otherwise **a new task** is created. The user is told that the done task
   was not used, with its days, or that the matching task is deleted. This
   is the case for time after the last day of a done task.

Deleted tasks never get past time, like when starting a time entry.

## Editing tasks

An edit that makes a task a duplicate of another active task would merge
them permanently. That can be a rename, a tag change, or making a done or
deleted task active again (reopening, undeleting). The CLI and web UI
therefore **ask for confirmation**, naming the task it would merge into.
Declining cancels the edit. Merges found during sync happen silently, as
there is nobody to ask.

## Duplicate tasks

Two **active** tasks (not done, not deleted) are **duplicates** if they have
the same normalized name *and* the same set of normalized tags. Tags are
compared as a set, so order and repeats do not matter. Comment, status,
dates, dependencies, time entries and annotations are not compared.

Done and deleted tasks never count as duplicates. A new task would otherwise
merge into them, and the "new task instead of a done one" rule for repeating
work would not hold.

Duplicates appear when instances create the same task while offline, or when
a confirmed rename or tag change makes one task match another. They are
merged automatically:

- **The oldest task wins.** That is the lowest ID, since task IDs are
  time-ordered UUIDv7. Its ID is kept.
- **Every field: the oldest non-empty value wins.** For each field, the value
  comes from the oldest merged task that has one. Example: an older task
  without a comment and a newer duplicate with comment `X` merge into the
  older task's ID with comment `X`.
  - Name spelling and status are never empty, so they always come from the
    winner.
  - The dependencies count as one field: the whole set comes from the oldest
    task that has any.
  - The schedule (`scheduled_date` with `scheduled_time`) counts as one
    field, so a date from one task is never combined with a time from
    another.
- **Time entries** of all merged tasks belong to the winner, together with
  their annotations.
- **Merges are permanent**: renaming or re-tagging later does not split them
  again.

How merges are recorded and propagated is described in
[sync.md](sync.md#duplicate-tasks-how-merges-are-recorded).

## Tables

Implemented in `db/models.go`. SQLite only; the Postgres support from the
project template has been removed. There are no foreign key constraints on
purpose: sync may import a row before the row it refers to.

| Table | Columns | Notes |
|---|---|---|
| `tasks` | id, name, comment, status, scheduled_date, scheduled_time, waiting_until, deadline, deleted, merged_into, timestamps | plus local-only `normalized_name` and identity key; `status` never stores `new` |
| `tags` | id, display name | id derived from the normalized name |
| `task_tags` | id, task_id, tag_id, deleted | id derived from `(task_id, tag_id)` |
| `task_dependencies` | id, task_id, depends_on, deleted | the tasks a waiting task waits for; id derived from `(task_id, depends_on)` |
| `time_entries` | id, task_id, start_at, end_at, annotation, deleted | `end_at` NULL while running, no limit on running entries; UTC, whole seconds |
| `meta` | key, value | local only: instance ID, DB schema version |
| `aliases` | task_number, entry_number, target_id, shown_at | local only ([Alias](#alias)): a task's row has entry number 0, its time entries' rows share its task number; `shown_at` only in task rows |

Go types: `Task`, `Tag`, `TaskTag`, `TaskDependency`, `TimeEntry`,
`StoredAlias`, plus
`TaskInfo`, a task as the user sees it, with merges resolved and fields
computed.

The sync columns and tables (per-field HLCs, `oplog`, `sync_state`, schema
versions) are in [sync.md](sync.md#consequences-for-the-db-schema).

In `db`:
- `FindOrCreateTask(name, tags)` does steps 2, 3 and 5 of Starting a time
  entry,
- `StartTimeEntry(taskID, at)` does steps 4 (reopening a stalled task), 6
  and 7,
- `Start(name, tags, at)` does all of them in one transaction,
- `AddTimeEntry(name, tags, start, end, days)` adds past time, choosing the
  task as in Which task gets past time,
- `EntryAliases`, `TaskAliases` and `ResolveAlias` number and look up
  aliases.

They report what happened so the interface can tell the user: whether an
existing task was used and with which stored spelling, whether it was
reopened, whether a done or deleted match was skipped, which tags are new,
and which time entries were stopped. Typo correction
(`normalize.FixTagTypos`) stays in the interface layer, before these calls.

## Out of scope

- **Several users.** Timelord has exactly one user. Nothing records who did
  the work.
- **Billing data in the database.** Rates, clients and the like are tags;
  reports provide the totals.
- **Encrypting the sync directory.** Timelord relies on the security of the
  file sync tool.

Alternative considered for the schema: a single time entries table with the
task name and tags inline (timewarrior-style log). Simpler, and it avoids
duplicate tasks under sync. But it has no place for task data such as
comment and status, and typos split reports into several tasks.
