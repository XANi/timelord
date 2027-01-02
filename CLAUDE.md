# timelord

Single-user time tracking software: Go CLI (`cmd/`, one file per subcommand) with a web UI
(`web/`) and a local SQLite database (`db/`).

## Code layout

- `cmd/`: CLI, one file per subcommand, registered from `init()`.
- `normalize/`: the only implementation of task name and tag normalization,
  plus the interface-only tag typo correction.
- `db/`: SQLite models and all reads and writes. Every write goes through a
  `writer` that records an `Op` for sync in the same transaction.
- `report/`: report queries and data (covered time, grouping, days),
  independent of the output format and shared by the CLI and the web UI;
  output formats in subpackages (`report/xlsx/`).
- `timespec/`: parsing and formatting of times and durations as users write
  them ("4h ago", "yesterday 15:04", "1w2d3h0m0s").
- `web/`: web UI.

## Architecture docs

Architecture and design notes live in `doc/`. Read the relevant one before
changing the related code, and update it when the design changes.

- `doc/data-model.md`: **terminology** (task, tag, comment, status, deadline,
  time entry, annotation, alias) and data rules: task states, deleting,
  normalization (where it runs, input typo correction), duplicate task rules,
  tables. Use these terms in code, UI and docs, and avoid the synonyms it
  lists.
- `doc/reports.md`: tag grouping, totals with overlapping time entries, day
  boundaries and time zones, deleted tasks in reports, calendar, deadlines.
- `doc/cli.md`: command-line syntax (tags, aliases, options), user-facing messages,
  merge confirmation, planned subcommands.
- `doc/sync.md`: offline sync between instances through a shared directory
  (per-instance append-only operation logs, CRDT merge rules, derived
  operations, duplicate task merging, versioning, failure handling) and what
  that requires from the DB schema.
