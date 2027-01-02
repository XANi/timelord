# Reports

Status: **partly implemented.** Queries, grouping, totals, days, deleted
tasks and the xlsx output are in `report/` and `report/xlsx/`, used by
`timelord report` ([cli.md](cli.md#report)). The terminal and web outputs,
the calendar and deadlines are not implemented yet.

How reports and the UI summarize time. Terms are defined in
[data-model.md](data-model.md).

## Query

A report is built from a query (`report.Query`), the same for every output
format:

- **Bounds** `[From, To)`: time entries are cut to them, so a time entry
  that starts before or ends after the report counts only with its part
  inside, and is marked as cut. A running time entry counts up to now.
  The CLI takes days, counted whole with `day_end` (see Days), exact
  times, or a period such as `:last-month` or `:week`
  ([cli.md](cli.md#report)); by default the current month.
- **Include tags**: only tasks with at least one of these tags. Empty
  includes every task, also tasks without tags.
- **Exclude tags**: from those, tasks with any of these tags are left out.
- Tags in both lists are written like any tag input and normalized
  (`Client: A` matches `client:a`). `prefix:*` matches every tag with that
  prefix: `client:*` is every task with a client.
- **Group by**: the tag prefixes of the hierarchy (see Grouping), from
  `group_by` in the config file unless the query sets its own.
- **Days**: time zone and day end, for splitting time into days.

Done tasks are included like any other; deleted tasks go to their own column
(see Deleted tasks).

## Report data

`report.Build` runs a query and returns `report.Report`, which output
formats only lay out; they compute nothing themselves:

- the days of the report,
- the selected tasks that have time in it, sorted by name, each with its
  time, its time on each day and its time entries,
- the time entries, cut to the bounds, sorted by start, each marked when
  running, cut or overlapping other time entries of the same task (with the
  overlapping time),
- the grouping hierarchy, each group with its covered time,
- the totals of each day and the grand total,
- the report **day by day**: each day with time, with the tasks that have
  time on it, grouped like the whole report, holding only that day's part of
  their time entries. Days follow `day_end` (see Days), so with
  `day_end: "06:00"` a night from 22:00 to 01:30 is all on the day it
  started.

Every time is covered time (see Totals) and is split between a normal and a
deleted value (see Deleted tasks).

## xlsx

`report/xlsx` writes a report as an Excel workbook (with
[excelize](https://github.com/xuri/excelize)) with four sheets:

- **By day**: the query (period, tags, grouping, day end, time zone), then a
  table with a row per day with time and its total, and under each day the
  groups and tasks with that day's time. Days follow `day_end`.
- **Totals**: the same query, then the hierarchy for the whole report:
  group rows in bold with a fill per level, task rows indented under them.

  Both tables give the time as `[h]:mm` and as decimal hours, deleted time
  in two extra columns when there are deleted tasks, and the grand total.
  Tasks with overlapping time entries are highlighted, deleted tasks are
  grey and italic, with a legend below the table.
- **Days**: a timesheet, one row per task and one column per day, weekends
  shaded, with totals per task and per day.
- **Time entries**: one row per time entry with its day, start, end,
  duration, hours, task, tags, annotation and notes (running, cut,
  overlapping, task deleted). Overlapping ones are highlighted. The header
  row has filters.

Times and durations are real Excel values (days, with number formats), so
they can be summed and charted; header rows are frozen.

## Grouping (soft hierarchy)

Users can group tasks in reports and in the UI by tag prefixes, for example
by client, then ticket:

```yaml
# timelord.yaml
group_by: [client, ticket]
```

```
client:a
  ticket:1234
    installing server        3h10m0s
  (no ticket)
    monthly maintenance      1h0m0s
client:b
  ticket:77
    installing server        2h0m0s
(no client)
  (no ticket)
    mowing the lawn          1h30m0s
```

- **Soft**: the hierarchy exists only in the config. Nothing about it is
  stored in the database or synced. Changing the list regroups everything
  immediately, and different instances may use different lists.
- The list gives the levels in order. Each level groups by the value of the
  task's tag with that prefix. Tasks are the leaves.
- A task without a tag for a level goes into a `(no <prefix>)` group at that
  level. Home tasks without `client:` stay visible.
- A task with several tags of the same prefix (`client:a` and `client:b`) is
  listed under each of them. Totals at a higher level count its time only
  once.
- Tags and the `group_by` prefixes are normalized while building the
  hierarchy, so `group_by: [Client]` matches `client:a` (see
  [data-model.md](data-model.md#where-normalization-runs)). Group headers
  show the tag's stored spelling.
- Grouping has no effect on task identity or deduplication.
- Tags whose prefix is not in the list, and plain tags, are not used for
  grouping but can still be used for filtering.

## Billing

Timelord stores no billing data. Clients, rates and anything else that
affects pricing are tags (`client:a`, `rate:senior`). Reports filter and
group by them, which gives the hours per client and per rate.

## Totals and overlapping time entries

Every total counts **covered time**: overlapping time is counted once, never
twice.

- Example: time entries 10:00-15:00 and 11:00-12:00 total **5 hours**, not 6.
- When time entries **of the same task** overlap, the task and its time
  entries are **highlighted**, so the user notices a timer they forgot to
  stop, or time added twice, and can correct it. Time entries of different
  tasks overlapping is not highlighted.
- A task's total is the covered time of its own time entries.
- A group's total, and the grand total, is the covered time of all time
  entries in it. When tasks in a group overlap, the group total is less than
  the sum of its tasks. This is the same rule that makes a task tagged with
  both `client:a` and `client:b` count once at higher levels.
- A running time entry counts up to now.
- Covered time is calculated separately for each time column (see Deleted
  tasks).

## Days

- **Time zone.** Reports use the machine's current time zone, unless the
  report is given a time zone option (`--timezone Europe/Warsaw`).
- **Day end.** The moment one day ends and the next begins is configurable,
  for shift work and similar cases. It defaults to midnight:

  ```yaml
  # timelord.yaml
  day_end: "06:00"
  ```

  With `day_end: "06:00"`, the day 2026-12-20 runs from 2026-12-20 06:00 to
  2026-12-21 06:00. A night shift from 22:00 to 05:00 then counts entirely
  for the day it started.
- Time entries that cross the day end are **split** between the two days.
- `day_end` is read from the config file already: it decides which task gets
  past time (see
  [data-model.md](data-model.md#which-task-gets-past-time)).
- The day end only affects how time entries are split into days. Task dates
  (scheduled date, waiting date, deadline) switch over at 00:00 local time;
  see [data-model.md](data-model.md#dates).
- **No rounding** for now.
- Durations use the format in [cli.md](cli.md#times-and-durations): Go's duration
  format with days and weeks added, `3h10m0s`.

## Deleted tasks

Deleted tasks are shown in reports in a distinct format, with their time
entries. The user can then decide whether the task was deleted too early and
should be undeleted, or was really cancelled.

- Their time is **not** part of the normal time column.
- When a report contains any deleted task, it gets an **extra time column**
  for the time of deleted tasks, at every level: task, group and grand
  total. Without deleted tasks the column is not shown.

```
                                time   deleted
client:a                     4h10m0s     45m0s
  installing server          3h10m0s
  monthly maintenance         1h0m0s
  old migration (deleted)                45m0s
```

## Calendar

A calendar of planned work, built from task dates. It covers tasks that are
neither done nor deleted:

- scheduled tasks at their `scheduled_date` and `scheduled_time`, or as
  all-day items when there is no time,
- deadlines as all-day items,
- waiting dates (`waiting_until`) as all-day items.

## Deadlines

`timelord deadlines` lists tasks with a deadline that are neither done nor
deleted:

- overdue tasks first,
- then tasks whose deadline falls within the next `deadline_days` days
  (config setting, default 7; overridable with `--days`),
- sorted by deadline.
