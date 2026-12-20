# Command-line interface

Status: **design, not implemented yet.** Only the `web` subcommand exists.

Terms are defined in [data-model.md](data-model.md). Each subcommand lives
in its own file in `cmd/`.

## Global options

| Option | Config key | Default |
|---|---|---|
| `--debug`, `-d` | | off |
| `--db-file` | `db_file` | `$XDG_DATA_HOME/timelord/timelord.sqlite3` |
| `--sync-dir` | `sync_dir` | `sync/` next to the database file |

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
- `--tag <tag>` / `-t <tag>`: repeatable.
- All other arguments form the task name, joined with single spaces.
- Typo correction and normalization are applied as described in
  [data-model.md](data-model.md#input-typo-correction-interface-only).
- Typo correction fixes `project;a` and `project::a` to `project:a`.
- An unquoted `;` ends the command in the shell, so the `;` correction only
  sees it when the tag is quoted (`"+project;a"`). In practice it matters
  most in the web UI.

## Messages

Commands that interpret the user's input say so. For example, with `TaskA`
tagged `project:A` existing and another task running:

```
$ timelord start taska "+project;a"
corrected tag "project;a" to "project:a"
using existing task "TaskA" [project:A]
stopped "other task" after 1h 20m
```

| Situation | Message |
|---|---|
| Tag typo corrected | `corrected tag "project;a" to "project:a"` |
| Stalled task reopened by `start` | `reopened "TaskA" (was stalled)` |
| Input matched a done task | `"TaskA" is done, started a new task` |
| Input matched a deleted task | `"TaskA" is deleted, started a new task` |
| Input matched a task stored with a different spelling | `using existing task "TaskA" [project:A]` |
| Tag that did not exist before | `new tag "client:x"` |
| Running time entry stopped by `start` | `stopped "<task>" after <duration>` |
| Rejected tag | `invalid tag ":a": empty prefix` |

## Confirming merges

An edit that would merge the task into an existing active one (rename, tag
change, reopening a done task, undeleting) asks first:

```
$ timelord edit <task> +client:a
this makes the task a duplicate of "installing server" [client:a] and merges it permanently
continue? [y/N]
```

Without a terminal to ask on, the edit is refused unless `--yes` is given.

## Subcommands (planned)

| Command | Does | Writes |
|---|---|---|
| `start <name> [tags]` | Starts a time entry; see [data-model.md](data-model.md#starting-a-time-entry). | yes |
| `stop` | Stops the running time entries. | yes |
| `edit <task> ...` | Changes a task; may ask to confirm a merge. | yes |
| `deadlines [--days N]` | Lists overdue and upcoming deadlines; see [reports.md](reports.md#deadlines). | no |
| `sync [--rebuild \| --repair \| --republish]` | Syncs with the sync directory; see [sync.md](sync.md). | yes |
| `web` | Runs the web UI. | yes, on its own schedule |

Every subcommand declares whether it writes. That decides when it syncs:
commands that write always sync, read-only ones (reports, showing the running
time entry) only when the last sync is older than the sync interval. See
[sync.md](sync.md#sync-directory-location-and-timing).
