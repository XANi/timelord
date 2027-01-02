# Command-line interface

Status: **partly implemented.** `start`, `stop`, `continue`, `show`,
`list`, `delete`, `report` and `web` exist; the rest of the subcommands
table is planned. Sync does not run
yet.

Terms are defined in [data-model.md](data-model.md). Each subcommand lives
in its own file in `cmd/`.

## Global options

| Option | Config key | Default |
|---|---|---|
| `--debug`, `-d` | | off |
| `--db-file` | `db_file` | `$XDG_DATA_HOME/timelord/timelord.sqlite3` |
| `--sync-dir` (planned) | `sync_dir` | `sync/` next to the database file |

The command line wins over the config file, and the config file wins over
the default. The config file is `$XDG_CONFIG_HOME/timelord/timelord.yaml`.

## Task name and tags

Tags are given either with a `+` marker or with an option. Both forms are
accepted and can be mixed:

```
timelord start installing server +client:a +urgent
timelord start installing server --tag client:a -t urgent
timelord start "installing server" +client:a -t "ticket: 1234"
```

- `+<tag>`: an argument starting with `+` is a tag.
- `--tag <tag>` / `-t <tag>`: repeatable. A comma does not separate tags:
  `-t "note:a,b"` is one tag.
- All other arguments form the task name, joined with single spaces.
- Typo correction and normalization are applied as described in
  [data-model.md](data-model.md#input-typo-correction-interface-only).
- Typo correction fixes `project;a` and `project::a` to `project:a`.
- An unquoted `;` ends the command in the shell, so the `;` correction only
  sees it when the tag is quoted (`"+project;a"`). In practice it matters
  most in the web UI.

## Aliases

Output that shows a task or a time entry gives its alias, so it can be
referred to without typing its name and tags:

```
$ timelord list :today
2026-12-20 Sun  3h0m0s
@1-3  09:00-10:30  1h30m0s  installing server [client:a]
@2-1  10:30-12:00  1h30m0s  call [client:b]
$ timelord start @1          # start a time entry on "installing server" [client:a]
$ timelord delete @2-1       # delete a time entry added by mistake
```

- `@3` is a task, `@3-2` one of its time entries; the first number is
  always the task's. See [data-model.md](data-model.md#alias) for how
  they are numbered and when a number goes to another task.
- They are numbered on this machine only: `@3` on another machine is
  likely another task.
- `list` puts the alias first, so the columns line up. Everywhere else,
  messages and `show` included, it ends the line: `started "installing
  server" [client:a] @1-4`.
- An argument that is `@` and a number, or two numbers joined by `-`, is an
  alias; `@work` is an ordinary word.
- An unknown alias is an error: `unknown alias @9; list shows the
  aliases of time entries and their tasks`.

## Times and durations

Options that take a time (`start --from`, `start --to`, `stop --to`)
accept, in the local time zone:

| Input | Means |
|---|---|
| `now` | now |
| `4h ago`, `1h30m ago`, `90m ago`, `2d ago` | a duration before now |
| `15:04`, `15:04:05` | that time today |
| `today 15:04`, `yesterday 15:04` | that time on that day |
| `2006-01-02 15:04`, `2006-01-02 15:04:05` | that date and time; `T` may replace the space |
| `2006-01-02T15:04:05+01:00` | RFC 3339, in its own time zone |

- A time of day is always today's, never yesterday's: at 09:00, `22:00` is
  later today, so `--from 22:00` is refused as being in the future, with a
  hint to write `yesterday 22:00`.
- Times are cut to whole seconds.

Durations are shown in Go's `time.Duration` format, cut to whole seconds,
with days (`d`, 24 hours) and weeks (`w`, 7 days) added above hours: `45s`,
`1h5m0s`, `2d3h0m0s`, `1w0d4h0m0s`. As in Go, every unit below the largest
one is written out, zeros included.

Durations given as input (`4h ago`, `stop --after 1h30m`) use the same units and may leave units
out or use decimals: `90m`, `1h30m`, `1h 30m`, `1.5h`, `2d`, `1w2d`.
Units below seconds are not accepted. A day is always 24 hours.

Parsing and formatting live in the `timespec` package, shared with the web
UI.

## Messages

Commands that interpret the user's input say so. For example, with `TaskA`
tagged `project:A` existing and another task running:

```
$ timelord start taska "+project;a"
corrected tag "project;a" to "project:a"
using existing task "TaskA" [project:A]
stopped "other task" after 1h20m0s @2-1
started "TaskA" [project:A] @1-2
```

| Situation | Message |
|---|---|
| Tag typo corrected | `corrected tag "project;a" to "project:a"` |
| Stalled task reopened by `start` | `reopened "TaskA" (was stalled)` |
| Input matched a done task | `"TaskA" is done, started a new task` |
| Past time (`--to`) outside the days of a done task | `"TaskA" is done (2026-12-01 to 2026-12-05), added the time entry to a new task` |
| Input matched a deleted task | `"TaskA" is deleted, started a new task` (with `--to`: `..., added the time entry to a new task`) |
| Input matched a task stored with a different spelling | `using existing task "TaskA" [project:A]` |
| Tag that did not exist before | `new tag "client:x"` |
| Running time entry stopped by `start`, `continue` or `stop` | `stopped "<task>" after <duration> @2-1` |
| Running time entry stopped in the past (`stop --to`, `stop --after`) | `stopped "TaskA" after 1h30m0s, at 10:30 @1-2` |
| `stop --to` before the running time entry started | `--to (08:30) is before the running time entry started (09:00)` |
| `stop --after` reaching past now | `--after 4h0m0s is in the future: the time entry started at 09:00 and has run for 3h0m0s` |
| Time entry started on an existing task | `started "TaskA" [project:A] @1-2` |
| Time entry started on a task created for it | `started new task "TaskA" [project:A] @1-1` |
| Time entry started in the past (`start --from`) | `started "TaskA" [project:A] at 10:15 @1-2` |
| Finished time entry added (`start --from --to`) | `added 1h0m0s to "TaskA" [project:A], 10:00 to 11:00 @1-3`, or `added ... to new task ...`, or `added ... to done task ...` |
| The new time entry overlaps another one | `overlaps time entry of "other" [a], 09:00 to 10:30 @2-1`, or `..., 09:00 still running @2-1` |
| Time given in the future | `--from "22:00" is in the future; for yesterday write "yesterday 22:00"` |
| `stop` with nothing running | `nothing is running` |
| `continue` with a time entry running | `"TaskA" [project:A] is already running @1-2` |
| Time entry deleted (`delete @1-2`) | `deleted time entry of "TaskA" [project:A], 10:00 to 11:00 @1-2` |
| Task deleted (`delete @1`) | `deleted task "TaskA" [project:A] @1` |
| Rejected tag | `invalid tag ":a": empty prefix` |

Messages name a task as `"name" [tag, tag]`, leaving out the brackets when
it has no tags. A message about a time entry ends with its
[alias](#aliases): `stopped "name" [tag, tag] after 1h0m0s @1-2`. Times in messages are `15:04` on today's date and
`2006-01-02 15:04` on other days; durations are in the format described in
[Times and durations](#times-and-durations).

## Confirming merges

An edit that would merge the task into an existing active one (rename, tag
change, reopening a done task, undeleting) asks first:

```
$ timelord edit <task> +client:a
this makes the task a duplicate of "installing server" [client:a] and merges it permanently
continue? [y/N]
```

Without a terminal to ask on, the edit is refused unless `--yes` is given.

## Subcommands

| Command | Does | Writes | Status |
|---|---|---|---|
| `start [--from T [--to T]] <name> [tags] \| @N` | Starts a time entry, now or in the past, or adds a finished one; see below. | yes | done |
| `stop [--to T \| --after D]` | Stops the running time entries, now or in the past; see below. | yes | done |
| `continue` | Starts a new time entry on the task of the last time entry; see below. | yes | done |
| `show [--template T]` | Shows what is being tracked, or what was tracked last; see below. `timelord` without a command does the same. | no | done |
| `list [:period \| --from D --to D]` | Lists time entries in chronological order, with their aliases; see below. | no | done |
| `delete @N-M \| @N ...` | Deletes time entries or tasks by their aliases; see below. | yes | done |
| `edit <task> ...` | Changes a task; may ask to confirm a merge. | yes | planned |
| `report [:period \| --from D --to D \| --month M] [-t tag] [-x tag] [--group-by P] -o FILE` | Writes a report; see below. | no | done (.xlsx) |
| `deadlines [--days N]` | Lists overdue and upcoming deadlines; see [reports.md](reports.md#deadlines). | no | planned |
| `sync [--rebuild \| --repair \| --republish]` | Syncs with the sync directory; see [sync.md](sync.md). | yes | planned |
| `web` | Runs the web UI. | yes, on its own schedule | server only |

Commands may be abbreviated to any prefix that matches only one of them:
`timelord sta fix login`, `timelord sh`, `timelord l :week`. A prefix of
several is refused with the candidates (`ambiguous command "st": start,
stop`), and a word that is not a prefix is an unknown command; typos are
not guessed, so a mistyped command never runs another one. In scripts and
the `show_template` status line, write commands in full: a future command
can make a prefix ambiguous.

Every subcommand declares whether it writes. That decides when it syncs:
commands that write always sync, read-only ones (reports, showing the running
time entry) only when the last sync is older than the sync interval. See
[sync.md](sync.md#sync-directory-location-and-timing).
In the code, a command declares it when it opens the database
(`app.openDB(writes)`).

## start

```
timelord start installing server +client:a                     # now
timelord start --from "30m ago" installing server +client:a    # since 30 minutes ago
timelord start --from "yesterday 14:00" --to "yesterday 16:30" installing server +client:a
```

- Without options it starts a time entry now; see
  [data-model.md](data-model.md#starting-a-time-entry) for how the task is
  found and what happens to the running time entry.
- `--from` starts it at that past time instead. Running time entries are
  stopped at that time, and the new one keeps running.
- `--from` with `--to` adds a finished time entry and changes nothing else:
  the running time entry keeps running and the task's status stays as it
  is. The time entry goes to the newest task with this name and tags that
  has time on the same days, even a done one; otherwise to the active task,
  otherwise to a new task. See
  [data-model.md](data-model.md#which-task-gets-past-time).
- Days end at `day_end` from the config file (`"06:00"`, default midnight;
  see [reports.md](reports.md#days)), in the machine's time zone.
- `--from` alone follows the rules of starting a time entry: a done task
  gets a new task, as the time entry keeps running.
- `--to` without `--from`, times in the future, and a `--to` that is not
  after `--from` are refused.
- Other time entries that overlap the new one are listed.
- A task's [alias](#aliases) instead of the name and tags,
  `timelord start @3`, stands for that task's name and tags, so the same
  rules apply: a done or deleted task's alias starts a new task. It
  cannot be combined with a name or tags, and a time entry's alias
  (`@3-2`) is refused.

## stop

```
timelord stop                    # now
timelord stop --to 16:30         # forgot to stop it at 16:30
timelord stop --to "2h ago"
timelord stop --after 1h30m      # it ran for 1h30m, then was left running
```

- Without options it stops every running time entry now.
- `--to` stops them at that time, given as in
  [Times and durations](#times-and-durations). It must not be in the future
  or before a running time entry started.
- `--after` stops each running time entry when it has run for that
  duration, counted from its own start. The result must not be in the
  future.
- `--to` and `--after` cannot be used together. An error stops nothing,
  even when several time entries are running.
- The message says when the time entry was stopped if that was in the past.

## continue

Starts a new time entry on the task of the last time entry: the running one,
or else the one that ended last (deleted time entries are ignored).

- If a time entry is running, nothing changes and the command says so.
- If that task is done or deleted, it works like `start` with the task's name
  and tags: an active task with the same name and tags is used, or a new one
  is created and the user is told why.
- The annotation is not copied; it belongs to the old time entry.

## show

```
timelord show
timelord                         # the same: show is the default command
```

Shows what is being tracked, and when nothing is, what was tracked last. It
is meant for plain CLI use and as a status line, so the output is a Go
[text/template](https://pkg.go.dev/text/template). The template is taken
from `--template`, then `show_template` in the config file, then the
default. A newline is added when the output does not end with one, so a
one-line template can be given without `\n`. The template runs once, also
when there are no time entries at all.

`timelord` without a command runs `show` with `show_template` or the
default; global options such as `--db-file` can still be given. An unknown
command is an error (`unknown command "stat", see timelord --help`), not
`show`.

Default output while tracking:

```
installing server [client:a, urgent] @3-2
started 10:20 [first: 2026-12-18 09:00], running, total 3h10m0s, current 1h5m0s
```

`@3-2` is the time entry's [alias](#aliases), `@3` its task's.

`[first: ...]` is when the task's first time entry started. It is left out
when the time entry shown is the task's first.

and when nothing is being tracked (only the first line if there are no time
entries yet):

```
no task is being tracked
last: installing server [client:a, urgent] @3-2
started 10:20 [first: 2026-12-18 09:00], stopped 11:25, total 3h10m0s, current 1h5m0s
```

For a status line:

```yaml
# timelord.yaml
show_template: '{{with .Current}}{{.Name}} {{dur .Duration}}{{else}}idle{{end}}'
```

| Data | Value |
|---|---|
| `.Current` | The running time entry. Empty when no task is being tracked. |
| `.Last` | The time entry that ran most recently: `.Current` while tracking, otherwise the one that ended last. Empty when there are no time entries. |

Both are empty (nil) rather than blank values, so test them with `with` or
`if`: `{{.Current.Name}}` fails with an error when nothing is being tracked.
If several time entries run at once, `.Current` is the latest started one.

Fields of `.Current` and `.Last`:

| Field | Value |
|---|---|
| `.Name`, `.Tags`, `.Comment`, `.Deadline`, `.TaskID` | The task. `.Tags` is a list of display spellings. |
| `.Status` | Shown status, `new` included. |
| `.Deleted` | Whether the task is deleted. |
| `.EntryID`, `.Annotation` | The time entry. |
| `.Alias`, `.EntryAlias` | The [aliases](#aliases) of the task, `@3`, and of the time entry, `@3-2`. |
| `.Start`, `.End` | Go `time.Time` in the local time zone; `.End` is zero while running. |
| `.TaskStart` | Go `time.Time`: when the task's first time entry started. Equal to `.Start` when this is the first; `{{if .TaskStart.Before .Start}}` tells them apart. |
| `.Running` | True while the time entry runs. |
| `.Duration` | Go `time.Duration`: how long this time entry ran, up to now while running. Whole seconds. |
| `.Total` | Go `time.Duration`, whole seconds: covered time of all the task's time entries, overlaps counted once ([reports.md](reports.md#totals-and-overlapping-time-entries)). |

### Template functions

| Function | Result |
|---|---|
| `dur .Duration` | `1h5m0s`, `2d3h0m0s`; see [Times and durations](#times-and-durations) |
| `clock .Start` | `15:04` today, `2006-01-02 15:04` on other days |
| `dayfmt .Start "15:04" "Mon 2 Jan 15:04"` | `.Start` in the first layout if it is today, in the second on other days; layouts as in `.Start.Format` (below) |
| `isToday .Start` | `true` on today's date, for `{{if isToday .Start}}...{{end}}` |
| `join .Tags ", "` | Go's `strings.Join` |
| `int .Duration.Hours` | A whole number, cut toward zero like Go's `int()`; a duration becomes nanoseconds |
| `add a b`, `sub a b`, `mul a b`, `div a b`, `mod a b` | `a + b`, `a - b`, `a * b`, `a / b`, `a % b` |

Arithmetic follows Go:

- Two integers give an integer; `div` drops the remainder (`div 7 2` is
  `3`), and `mod` gives the remainder.
- A decimal operand gives a decimal result (`div 7.0 2` is `3.5`). `mod`
  needs integers: convert with `int` first.
- A duration stays a duration when the result is an integer, so it can be
  given to `dur`: `dur (sub .Total .Duration)` is the task's time before
  this time entry, `dur (mul .Duration 2)` twice this time entry.
- Calls nest with parentheses, innermost first:
  `mod (int .Duration.Minutes) 60`.
- Literals written with an exponent are decimals in templates: `60e9` is
  `60000000000.0`. Write `60000000000` for integer arithmetic.
- Anything that is not a number, and division by zero, stops the template
  with an error instead of giving 0.

"Today" in `clock`, `dayfmt` and `isToday` is the calendar date in the local
time zone, switching at midnight; `day_end` is not used. `clock .Start` is
the same as `dayfmt .Start "15:04" "2006-01-02 15:04"`. The default template
with your own date layout:

```
started {{dayfmt .Start "15:04" "Mon 2 Jan 15:04"}}, {{if .Running}}running{{else}}stopped {{dayfmt .End "15:04" "Mon 2 Jan 15:04"}}{{end}}, ...
```

### Your own time and duration formats

`dur` and `clock` are only conveniences. `.Start` and `.End` are Go
[`time.Time`](https://pkg.go.dev/time#Time) values, and `.Duration` and
`.Total` are Go [`time.Duration`](https://pkg.go.dev/time#Duration) values,
so a template can call their methods to format them any other way. Method
calls chain: `.Start.UTC.Format "15:04"`; arguments follow the method name,
separated by spaces; parentheses group a call whose result is used further:
`(.Duration.Truncate 60e9).Minutes`.

**Times.** `.Format` takes a layout: Go's reference time,
`Mon Jan 2 15:04:05 MST 2006`, written the way the result should look.
Examples for a time entry started on Sunday 2026-12-20 at 09:05:07 in
Warsaw:

| Template | Output |
|---|---|
| `{{.Start.Format "15:04"}}` | `09:05` |
| `{{.Start.Format "Mon 2 Jan 15:04:05"}}` | `Sun 20 Dec 09:05:07` |
| `{{.Start.Format "2006-01-02T15:04:05Z07:00"}}` | `2026-12-20T09:05:07+01:00` (RFC 3339) |
| `{{.Start.UTC.Format "15:04"}}` | `08:05`: in UTC instead of local time |
| `{{.Start.Unix}}` | `1797753907`: seconds since 1970, for scripts |

Layout parts: `2006` year; `01`, `1`, `Jan`, `January` month; `02`, `2`,
`_2` day; `Mon`, `Monday` weekday; `15` hour (24-hour clock); `03`, `3`
hour (12-hour clock) with `PM`; `04` minute; `05` second; `MST`, `-07:00`
time zone. Anything else is copied as it is. The full list is in the
[time package](https://pkg.go.dev/time#pkg-constants).

**Durations.** Examples for a time entry that has run 1h5m30s:

| Template | Output |
|---|---|
| `{{dur .Duration}}` | `1h5m30s`: Go's format with days and weeks |
| `{{.Duration}}` | `1h5m30s`: Go's own format, hours are the largest unit (`50h0m0s`, where `dur` gives `2d2h0m0s`) |
| `{{printf "%.2f" .Duration.Hours}}` | `1.09`: decimal hours, for example for billing |
| `{{.Duration.Seconds}}` | `3930`: seconds, for scripts |
| `{{printf "%.0f" (.Duration.Truncate 60e9).Minutes}}` | `65`: whole minutes |
| `{{.Duration.Round 60e9}}` | `1h6m0s`: rounded to the minute |
| `{{dur (.Duration.Truncate 60e9)}}` | `1h5m0s`: cut to the minute |
| `{{printf "%02d:%02d" (int .Duration.Hours) (mod (int .Duration.Minutes) 60)}}` | `01:05`: hours and minutes |
| `{{printf "%.2f" (mul .Duration.Hours 80)}}` | `87.33`: amount at a rate of 80 per hour |
| `{{dur (mul .Duration 2)}}` | `2h11m0s`: arithmetic on durations, see [Template functions](#template-functions) |

- `.Hours`, `.Minutes` and `.Seconds` are decimal numbers; `printf` sets how
  many decimals to show.
- `Round` and `Truncate` take a duration in nanoseconds: `60e9` is a
  minute, `900e9` 15 minutes, `3600e9` an hour.
- The `01:05` example is Go's
  `fmt.Sprintf("%02d:%02d", int(d.Hours()), int(d.Minutes())%60)` written
  with the template functions.

The examples are checked by `TestShowOwnFormats` in `cmd/tracking_test.go`.

## list

```
timelord list                    # this week
timelord list :last-month
timelord list --from 2026-12-01 --to yesterday
```

Lists time entries in chronological order, day by day, each with its
[alias](#aliases) first:

```
2026-12-14 Mon  1h30m0s
@2-1  09:00-10:30             1h30m0s  install [client:a]

2026-12-18 Fri  2h0m0s
@3-1  23:00-2026-12-19 01:00  2h0m0s   night

2026-12-20 Sun  1h30m0s
@4-1  09:00-now               1h30m0s  call [client:b]: about the server

total 5h0m0s
```

- The period is one of `:today`, `:yesterday`, `:week`, `:last-week`,
  `:month` and `:last-month`; this week by default. Weeks start on
  `week_start` from the config file (`monday`, `sun`, ...; default Monday).
- `--from` and `--to` work as in [report](#report): a day, counted whole, or
  a time. They cannot be combined with a period; given alone, the other end
  is this week's.
- Days end at `day_end`, and a time entry is listed under the day it
  started on. Its end shows the date when it is on a later day; a running
  time entry ends in `now`.
- A time entry overlapping the period is listed whole, also when it
  started before it.
- Each day shows its time, and with more than one day the total follows;
  overlapping time counts once, as in reports.
- The annotation follows the task after `: `.
- Time entries of deleted tasks are left out.

## delete

```
timelord delete @3-2             # a time entry
timelord delete @3-2 @3-4 @5     # two time entries and a task
```

Deletes by [alias](#aliases), as described in
[data-model.md](data-model.md): a time entry (`@3-2`) is hidden everywhere,
reports included; a task (`@3`) gets its deleted flag, and reports still
show it and its time separately.

- Every alias is checked before anything is deleted: an unknown
  alias, or something deleted already, deletes nothing.
- Each deletion is reported, with the time entry's times.
- There is no undelete command yet.

## report

```
timelord report -o december.xlsx                         # this month so far
timelord report :last-month -o november.xlsx
timelord report --month 2026-11 -t client:a -o a.xlsx
timelord report --from 2026-12-01 --to 2026-12-15 -t "client:*" -x client:c -o r.xlsx
timelord report --group-by client,ticket -o r.xlsx
```

Writes a report of the time spent; see [reports.md](reports.md) for what it
contains.

- `--from` and `--to` take a day (`2026-12-01`, `today`, `yesterday`),
  counted whole: `--to 2026-12-15` includes that day. Days end at `day_end`.
  They also take a time, as in [Times and durations](#times-and-durations),
  for exact bounds.
- `--month YYYY-MM` is the whole month, and cannot be combined with
  `--from` or `--to`. Without any of them the report covers the current
  month up to the end of today.
- A period, as in [list](#list) (`:today`, `:yesterday`, `:week`,
  `:last-week`, `:month`, `:last-month`), is reported whole, so `:month`
  includes the rest of the month. It cannot be combined with `--month`,
  `--from` or `--to`. Weeks start on `week_start`.
- `-t`/`--tag` keeps only tasks with any of the given tags, `-x`/`--exclude`
  then leaves out tasks with any of those. Both repeat, and `prefix:*`
  matches every tag with that prefix (see
  [reports.md](reports.md#query)).
- `--group-by` sets the grouping prefixes, repeated or comma separated,
  instead of `group_by` from the config file.
- The workbook has the time day by day on its first sheet and the totals
  on the second; see [reports.md](reports.md#xlsx).
- `-o`/`--output` is required; the format comes from the extension. Only
  `.xlsx` exists so far. An existing file is overwritten.
- It prints `wrote <file>: <n> tasks, <time>`, plus the time of deleted
  tasks when there is any.

