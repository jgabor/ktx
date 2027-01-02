# Database safety contract

ktx database access is forward-only. Database-backed commands prepare a
supported older schema automatically. Query and inspection operations are
read-only after that. Development, tests, CI, and rehearsal must never access
the ambient live database.

Related contracts: [schema readiness](schema-readiness.md) and
[critical-path performance and availability](critical-path-performance.md).

## Command classes

| Class                        | Surfaces                                                                                                                       | Database behavior                                                                                       |
| ---------------------------- | ------------------------------------------------------------------------------------------------------------------------------ | ------------------------------------------------------------------------------------------------------- |
| DB-free                      | Help, version, init, config and plugin management, `db path`, prices, replay-file, corpus generation, and comparison preflight | Never opens or creates a ktx database.                                                                  |
| Experiment archives          | `bench list`, `show`, `summarize`, `validate`, and `screen`                                                                    | Never opens your ktx database. Validation reads private copies of the databases retained in an archive. |
| Query                        | `get`, `read`, `list`, `stats`, `decompress`, `bench report`, `telemetry list`                                                 | Opens with SQLite `mode=ro` and `query_only`.                                                           |
| Existing-artifact inspection | `doctor`, `db report`, `bench export`                                                                                          | Read-only. Keeps each command's own missing-input result.                                               |
| Writers                      | `write`, `compress`, `hook`, `run`, telemetry record and collectors, benchmark run and replay                                  | May create a missing database, and migrates a supported older schema before writing.                    |
| Explicit migration           | `ktx db migrate`                                                                                                               | For diagnosis and rehearsal only. Normal use never requires it. It does not create a missing database.  |
| Isolated owner databases     | Benchmark compare and rank                                                                                                     | A fresh database per attempt. Reused attempt directories are rejected.                                  |
| Forbidden                    | Any development, test, CI, or rehearsal command that could find your normal database                                           | Use a fresh disposable application root, and for migration rehearsal a seeded temporary database.       |

Optimization commands:

| Command                                     | Behavior                                                                                               |
| ------------------------------------------- | ------------------------------------------------------------------------------------------------------ |
| `ktx optimize`                              | Offline screening. Writes private result files only.                                                   |
| `ktx optimize --live --model ...`           | Explicit and potentially paid. Uses isolated databases per attempt, never your database.               |
| `ktx optimize show <id>`                    | Read-only. Reads private copies of retained attempt databases.                                         |
| `ktx optimize apply <id> --dry-run`         | Read-only preview. Writes nothing.                                                                     |
| `ktx optimize apply <id>` / `rollback <id>` | Writes only the captured config target and private recovery files. Refuses conflicts and unsafe paths. |

An explicit `--config` does not prove a target is disposable. Do not run live
qualification, change an operator's config, or read ambient data just to verify
this feature. See
[configuration optimization](../guides/pipelines.md#configuration-optimization).

The database path is the explicit flag, then `KTX_DB`, then
`$XDG_DATA_HOME/ktx/ktx.db`. `KTX_DB` selects a path; it does not prove that the
path is disposable.

## Query behavior

- A supported older database is prepared automatically, then reopened
  read-only. The schema is checked again under the new lock.
- An absent database stays absent and reads as logically empty. `list`, `stats`,
  and `bench report` return empty results; record lookups return not found. No
  directory, database, WAL, or SHM file is created.
- A query holds shared ownership for the life of its handle, except where
  reports [read in short turns](critical-path-performance.md#participants-and-availability).
- A killed writer can leave a rollback journal that a read-only connection
  cannot apply. Queries, inspection, and `ktx db migrate` then take the
  exclusive lock and let SQLite undo the unfinished transaction. Benchmark
  archive inspection never does this.

Genuinely read-only commands create no coordination files or database state.
Writer-preferred locking is described under
[participants and availability](critical-path-performance.md#participants-and-availability).

## Forward migration

- Writers and `ktx db migrate` share one migration path keyed on
  `PRAGMA user_version`.
- Each migration runs in a transaction. The upgrade from schema 15 commits
  resumable batches, and the next database-backed command resumes an interrupted
  one. The final transaction publishes the current schema.
- Migration never backfills or infers evidence. Values that older schemas did
  not record stay NULL or unknown.
- Writers recheck `user_version` under their lock. If a newer binary upgraded
  the database meanwhile, the stale writer fails and commits nothing.

Collection continuity needs recorded stopped or interrupted evidence that spans
the requested end. Without it, reports show a `missing_closure` gap.

## Newer schemas

A binary that finds a schema newer than it supports exits `5` with code
`schema-incompatible` before writing:

```json
{
  "error": {
    "code": "schema-incompatible",
    "actual_schema": 18,
    "maximum_schema": 17,
    "database_path": "/canonical/path/to/ktx.db",
    "executable_path": "/canonical/path/to/ktx",
    "correction": "..."
  }
}
```

Install a binary that supports the schema. Never lower `PRAGMA user_version`.

The OpenCode plugin reports this once per loaded instance, and stays quiet while
the binary path and the database, WAL, and SHM metadata are unchanged. Required
benchmark collection still fails.

## Doctor

`ktx doctor` also reports, without changing anything:

- `database_file_size`, `database_wal_file_size`, and `database_shm_file_size`:
  `observed` (bytes, including zero), `absent`, or `unavailable`. These are
  independent `stat` calls, not a snapshot or a reclaimable-space estimate. Use
  `ktx db report` for record totals and payload bytes.
- [Pipeline diagnostics](../guides/pipelines.md#read-only-pipeline-diagnostics)
  for the active configuration.

## Hermetic development and CI verification

`mage test`, `mage check`, `mage verify`, `mage replayFixture`, and
`mage opencodeTelemetryFixture` each allocate a disposable application root.
They unset `KTX_DB` and place `HOME`, `XDG_DATA_HOME`, `XDG_CONFIG_HOME`,
`XDG_CACHE_HOME`, `XDG_STATE_HOME`, and `TMPDIR` below that root. Tool caches
stay outside it through `GOCACHE`, `GOMODCACHE`, `BUN_INSTALL_CACHE_DIR`, and
`GOLANGCI_LINT_CACHE`.

These targets audit every database access and reject the ambient default
database, the incoming `KTX_DB`, and database paths outside the disposable root.
Success prints a summary with `forbidden=0`.

For a command that bypasses Mage, use the same isolation through `ktx_verify`:

```sh
ktx_verify() (
  root=$(mktemp -d "${TMPDIR:-/tmp}/ktx-verify.XXXXXX") || return
  trap 'rm -rf "$root"' EXIT HUP INT TERM
  mkdir -p "$root/home" "$root/data" "$root/config" "$root/cache" "$root/state" "$root/tmp"
  node=${KTX_TEST_NODE:-$(node -p process.execPath 2>/dev/null)}
  bun=${KTX_TEST_BUN:-$(bun -p process.execPath 2>/dev/null)}
  env -u KTX_DB \
    HOME="$root/home" XDG_DATA_HOME="$root/data" \
    XDG_CONFIG_HOME="$root/config" XDG_CACHE_HOME="$root/cache" \
    XDG_STATE_HOME="$root/state" TMPDIR="$root/tmp" \
    KTX_VERIFY_ROOT="$root" KTX_TEST_NODE="$node" KTX_TEST_BUN="$bun" \
    "$@"
)
```

The development database boundary rejects a database outside
`KTX_VERIFY_ROOT`. Never point development verification at the live database.
`node` and `bun` are resolved before `HOME` changes, because version-manager
shims can fail under a disposable `HOME`.

## Migration rehearsal

Rehearse only against an explicitly seeded temporary database:

```sh
root=$(mktemp -d)
trap 'rm -rf "$root"' EXIT
mkdir -p "$root/home" "$root/data" "$root/config" "$root/cache" "$root/state"
install -m 0600 /path/to/seeded-ktx.db "$root/rehearsal.db"

env -u KTX_DB HOME="$root/home" XDG_DATA_HOME="$root/data" \
  XDG_CONFIG_HOME="$root/config" XDG_CACHE_HOME="$root/cache" \
  XDG_STATE_HOME="$root/state" KTX_DB="$root/rehearsal.db" \
  ./build/ktx doctor --format json

env -u KTX_DB HOME="$root/home" XDG_DATA_HOME="$root/data" \
  XDG_CONFIG_HOME="$root/config" XDG_CACHE_HOME="$root/cache" \
  XDG_STATE_HOME="$root/state" KTX_DB="$root/rehearsal.db" \
  ./build/ktx db migrate
```

Do not copy, stat, open, or relabel the ambient live database as a rehearsal
target.
