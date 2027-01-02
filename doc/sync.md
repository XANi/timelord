# Sync architecture

Status: **design, not implemented yet.** Hooks already in place in `db`:
every local change passes an `Op` to the `OpRecorder` inside its
transaction (a no-op `NopRecorder` for now), and `Reconcile` writes the
derived operations.

Timelord instances must be able to sync without a network connection between
them, using only a shared directory (Syncthing, Dropbox/Nextcloud, NFS/SMB share,
USB stick, ...). The sync tool moving files around is assumed to be dumb and
unreliable: it does not merge file contents, on concurrent edits of one file it
keeps one version and renames the other (`*.sync-conflict-*`, "conflicted
copy", ...), and it may lose, truncate, roll back or delete files.

Terms (task, tag, comment, time entry, annotation) and the rules for
duplicate tasks are defined in [data-model.md](data-model.md).

## Core rules

1. **One writer per file.** Every file in the shared directory has exactly one
   writer (the instance that created it). File-level conflicts are impossible,
   so all merging happens in timelord code, deterministically. This is why the
   design is **not** "one CRDT file per task": two offline instances editing the
   same task file would produce sync-tool conflict copies.
2. **The sync directory is a transport, not storage.** Every instance keeps a
   full copy of the operation log in its own SQLite database. Losing the sync
   directory loses nothing that cannot be re-exported.
3. **Import is additive only.** Data is removed only by explicit tombstone
   operations. A file disappearing from the sync directory never deletes or
   changes anything locally.

## Layout

```
<sync-dir>/
  .timelord-sync                 # marker: sync directory ID (see Failure handling)
  <instance-id>/                 # e.g. laptop-0193e6a2-7c1d-7b3e-9f00-6a1c2d3e4f50
    instance.json                # sync schema version, hostname, app version
    0000000001-0000000042.jsonl  # immutable segment: ops with seq 1..42
    0000000043-0000000047.jsonl
  <other-instance-id>/
    ...
```

- **Instance ID** is `<hostname>-<uuid>`:
  - generated **once**, on database initialization: the current hostname
    plus a new random UUID,
  - hostname sanitized for use as a directory name (lowercased, anything
    outside `[a-z0-9.-]` replaced by `-`, length-limited); the UUID is always
    the fixed-length suffix, so the ID can be split even though hostnames
    contain `-`,
  - **stored in SQLite (`meta` table) and only ever read from there afterwards.** Renaming
    the machine does not change the instance ID, so the instance keeps writing
    to the same directory,
  - never derived from the shared directory,
  - the hostname part is only there to make directories recognizable to
    humans; identity and HLC tie-breaking use the full string.
- Each instance numbers its own operations with a gapless sequence number
  (`seq`); an operation is globally identified by `(instance_id, seq)`.
- **Segments are immutable** and named by the `seq` range they contain
  (zero-padded, so they sort in write order). Written to a temp file
  (`.tmp-*`, ignored by readers), fsynced, then renamed into place; readers
  never see a half-written segment.
- Each segment starts with a header line holding the sync schema version and
  the `seq` range, and ends with a trailer line with the op count and a
  checksum of the preceding lines, so truncated or corrupted files are
  detectable.
- `instance.json` is the only file that gets rewritten, always by its one
  writer, via temp file and rename. It tells other instances which sync
  schema version this instance runs (see Versioning).
- **SQLite never lives in the sync directory.** Its WAL/locking do not survive
  file syncing.

## Sync directory location and timing

- Set by `sync_dir` in the config or `--sync-dir` on the command line. The
  command line wins.
- **Default: `sync/` next to the database file.** That directory is local,
  so sync does nothing useful until it is pointed at (or replaced by) a
  shared directory. It still works the same way, so turning sync on later
  needs no migration.
- The time of the **last sync attempt** is stored in SQLite (`sync_state`).
  The sync interval is the config setting `sync_interval`, default 5 minutes.
- **CLI commands that write** (start, stop, edit, ...) always sync: import
  before the change, so the change sees the other machines' data, and export
  after it.
- **Read-only CLI commands** (reports, showing the running time entry, ...)
  sync only when the last sync attempt is older than the sync interval.
  Running a batch of reports therefore does not scan the sync directory each
  time.
- The interval counts from the last *attempt*, so a refused or failed sync
  (see Versioning, Failure handling) is retried and reported at most once
  per interval, not on every command.
- **Web server**: imports every minute and exports as described in Writing.
- `timelord sync` syncs on demand, regardless of the interval.

## Operations

One JSON object per line, e.g.:

```json
{"instance":"<instance-id>","seq":43,"hlc":"<hybrid logical clock>","type":"time_entry.set","id":"<entity uuid>","fields":{"end_at":"2026-12-20T15:04:05Z"}}
```

- `type` is `<entity>.set`, entity being one of `task`, `tag`, `task_tag`,
  `task_dependency`, `time_entry`.
- Deleting is a `set` of the `deleted` field. Because fields merge
  independently, an edit of another field made elsewhere never undoes a
  delete. What `deleted` means differs per entity:
  - task: a visible, reversible flag; the task stays in reports,
  - time entry: hidden everywhere,
  - task tag: the tag is removed from the task,
  - task dependency: the task no longer waits for that task.
- `fields` carries only changed fields, by column name. Local-only columns
  (`normalized_name`, `identity_key`, the `meta` and `aliases` tables) are
  never synced.

## Writing: per event logically, batched physically

- **The CRDT unit is a single operation**, created per user action (start
  a timer, add an annotation, ...).
- **Durability comes from SQLite, not from the sync directory.** A local change
  appends the op to the `oplog` table *and* applies it to the materialized
  tables in **one SQLite transaction**. There is no window where the change is
  in the database but not in the log, or the reverse.
- **Export is batched.** Ops are written to the sync directory as one segment
  containing all not-yet-exported ops (`seq > exported_seq`):
  - CLI: at the end of every command that changed something,
  - web server: periodically (e.g. every minute, only if there is something to
    export) and on shutdown,
  - explicitly via `timelord sync`.

  A crash between commit and export loses nothing: the next export picks the
  ops up from `oplog`.
- **Exports on one machine are serialized.** The CLI and the web server can
  run at the same time on the same database and would otherwise both write
  to the instance's directory. Exporting holds a lock file next to the
  database (local disk, not the sync directory). The segment range is taken
  from `exported_seq` while holding it.
- One file per op would also be correct, but produces many tiny files and
  slow directory scans for no gain, since the SQLite oplog already gives
  per-event durability.

## Reading / import

- On sync, scan other instances' directories for segments not seen yet,
  verify the trailer checksum, and apply ops in one transaction per segment:
  `INSERT OR IGNORE` into `oplog` (keyed by `(instance, seq)`), then apply to
  the materialized tables.
- Applying is **idempotent and commutative**: re-reading a segment, reading
  segments out of order or seeing the same op twice is harmless. Instances can
  sync in any order, any number of times, and converge.
- Segments that fail verification are skipped with a warning and retried on
  the next sync (the sync tool may still be transferring them).
- Imported ops of *other* instances are stored in `oplog` too, so every
  instance holds the complete history and the materialized tables can be
  rebuilt from `oplog` alone (planned `timelord sync --rebuild`).

## Merge rules (CRDT)

Hand-rolled; a general CRDT library (e.g. Automerge) is overkill for
record-shaped data.

- **Per-field last-writer-wins register.** Each field remembers the HLC of the
  change that set it; an incoming change wins if its `(hlc, instance_id)` is
  greater. Per-field (not per-row) so that concurrent edits of different fields
  of the same record on different instances both survive.
- **Ordering uses a hybrid logical clock** (wall clock + logical counter), not
  plain wall-clock time, so clock skew between machines cannot reorder an
  instance's own causally-later edits. The tracked `start`/`end` times
  themselves stay as plain wall-clock data.

- **Some merged states are flagged, not fixed.** A time entry whose `end` is
  before its `start` (start edited on one machine, end on another), or a
  waiting dependency cycle (each half set on a different machine), is shown
  as a warning. Nothing is changed automatically.

## Derived operations

Some operations are not typed by the user but follow from the data. After an
import, and after local changes, the instance checks for these cases and
writes the operations itself:

- **Duplicate tasks** are merged (see below).
- **More than one running time entry.** That happens when time entries were
  started on two machines while offline. All running time entries except the
  one with the latest `start` are stopped: their `end` is set to that latest
  `start`.

Each rule depends only on the converged data. Several instances may detect
the same case and write the same values, which is harmless. The running
time entry rule is an app rule, not a schema constraint, so running several
time entries at once can become an option later.

## Tags: no duplicates by construction

- **A tag's ID is derived from its normalized name** (UUIDv5 in a fixed
  timelord namespace; normalization in
  [data-model.md](data-model.md#normalization)). Two instances creating
  `Client:A` and `client:a` offline produce the same tag ID, so tags never
  need merging.
- The display form (original spelling) is an ordinary LWW field of the tag.
- This does not work for tasks: tasks get renamed, so their identity cannot be
  their name.
- Task tags are links `(task_id, tag_id)` whose ID is derived from the pair,
  with an LWW `deleted` field: adding and removing a tag on different
  instances converges like any other field.

## Duplicate tasks: how merges are recorded

What counts as a duplicate and what a merge produces are defined in
[data-model.md](data-model.md#duplicate-tasks). Here is how that is achieved
under sync.

- Detection runs on the converged state: after import, and after any local
  create, rename, tag change, reopen or undelete. Only active tasks (not done,
  not deleted) are considered.
- Local renames and tag changes that would cause a merge are confirmed by the
  user first (see [data-model.md](data-model.md#editing-tasks)). Merges found
  after an import happen without asking.
- The winner (lowest task ID) depends only on the data, so every instance
  picks the same winner without coordination.
- The merge is an **explicit operation**: the instance that detects
  duplicates writes `task.set {merged_into: <winner id>}` for each loser.
  Several instances may detect the same duplicate and write the same op;
  that is harmless, the values are identical.
- `merged_into` always points to a lower ID, so merge chains cannot form
  cycles; readers follow the chain to the final task.
- Time entries keep the `task_id` they were created with; the materialized
  view resolves it through `merged_into`, so no time entry ops are
  rewritten. Annotations are a field of the time entry and are not affected
  at all.
- **Fields are computed, not copied.** For each field, the value shown for a
  merged task is the first non-empty value of the winner and its losers,
  ordered by task ID; the dependencies count as one field. It is computed
  from the converged state, so every instance shows the same values, and a
  value that arrives on a loser after the merge still counts. No field ops
  are written by the merge itself.
- Editing a field of a merged task writes the new value to the winner and
  empties that field on the losers. That way an edit, including clearing a
  field, does what the user sees.
- Known limitation: an edit to a loser made on an instance that had not seen
  the merge yet is kept on the loser's row. It only shows where no older
  merged task has a value for that field, so name, status and tag edits
  never show.

## Versioning

Two version numbers, both independent of the app version:

- **DB schema version.** Version of the local SQLite schema, stored in the
  database and used to run migrations. It is local to each instance and
  never compared with other instances.
- **Sync schema version.** Version of the segment and op format and of the
  merge rules. It increases **only when sync code changes**, not with every
  app release.

Rules:

- Every segment header carries the sync schema version it was written with,
  and every instance publishes its current one in `instance.json`.
- **Sync is refused when any instance runs a newer sync schema than the local
  one**, according to its `instance.json` or any segment header. Nothing is
  imported or exported, and the user is told which instance is newer and to
  upgrade. Local work continues: ops stay in `oplog` and are exported after
  the upgrade.
- An instance must be able to read every older sync schema version, as old
  segments stay in the sync directory.

## Failure handling (bad sync software, empty directory, ...)

| Situation | What happens |
|---|---|
| Sync directory emptied / files deleted | Nothing changes locally (import is additive). Each instance re-exports its own missing segments from `oplog` on the next sync. |
| Own instance directory missing or has gaps | Detected by comparing segment `seq` ranges with `exported_seq`; missing ranges are rewritten from `oplog`. Safe because the instance is that directory's only writer. |
| Directory rolled back to an old state | Same as above: newer own segments are re-exported, other instances still hold everything in their `oplog`. |
| Truncated / corrupted segment | Fails the trailer checksum, skipped with a warning. If it is one of ours, it is rewritten from `oplog`. |
| Unmounted mountpoint / wrong directory | `.timelord-sync` holds the sync directory ID, also stored locally on first sync. If the marker is missing or has a different ID, sync **refuses to write** and warns, so an empty mountpoint is not filled with data. `timelord sync --repair` re-creates the marker and re-exports everything. |
| Instance that died for good | Its ops live on in every other instance's `oplog` and materialized state. A new instance joining after the files were lost would not get them, unless a survivor re-publishes them (planned `timelord sync --republish`: writes other instances' ops into its *own* directory; harmless because ops are idempotent and keyed by origin `(instance, seq)`). |
| Instance with a newer sync schema | Sync is refused until this instance is upgraded; see Versioning. |
| Cloned database (two machines with the same instance ID) | Detected when our directory contains a segment whose ops differ from our `oplog` for the same `seq`. Sync stops with an error; the clone must generate a new instance ID. A mismatch between the stored hostname part and the current hostname is logged as a hint (possible clone), not an error, since machines get renamed. |

The local SQLite database is the real data store and the thing to back up;
the sync directory can always be rebuilt from any up-to-date instance.

## Consequences for the DB schema

- **IDs are generated locally**, never autoincrement:
  - UUIDv7 for tasks and time entries,
  - derived (UUIDv5) for tags, from the normalized name,
  - derived for tag links, from `(task_id, tag_id)`,
  - derived for task dependencies, from `(task_id, depends_on)`.
- **Per-field HLCs must be stored** alongside each row (JSON column or a side
  table) to resolve incoming changes.
- Sync bookkeeping tables: `oplog` (all ops, own and imported),
  `sync_state` (instance ID, sync directory ID, `exported_seq`, seen
  segments, time of the last sync attempt).
  The instance ID is written there on database initialization and never
  recomputed.
- `tasks.merged_into` (nullable) for duplicate merging.
- `tasks.normalized_name` plus an identity key, a hash of the normalized name
  and the sorted normalized tag set, both kept up to date locally (not synced)
  and indexed, so duplicate detection is an index lookup.
- **No constraint on running time entries** (`end IS NULL`): the schema
  allows several. Keeping one running is an app rule (see Derived
  operations).
- `deleted` on `tasks`, `task_tags`, `task_dependencies` and `time_entries`.
- DB schema version and sync schema version stored in the database (see
  Versioning).
- **Log growth**: logs grow forever; fine for time-tracking volumes. If it ever
  matters, an instance can write a snapshot of its state and drop its own old
  segments.

The tables themselves are described in
[data-model.md](data-model.md#tables-direction-not-final).
