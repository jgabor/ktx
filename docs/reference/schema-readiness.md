# Schema readiness contract

Opening the database prepares it.
Preparation is automatic for every supported older schema,
so no normal workflow needs a separate migration command. It can
write even when the requested operation is a query. `ktx db migrate` remains for
diagnosis and rehearsal.

## Database state matrix

| Surface                                            | Missing database                              | Current schema                  | Supported older schema          |
| -------------------------------------------------- | --------------------------------------------- | ------------------------------- | ------------------------------- |
| DB-free commands                                   | No database access                            | No database access              | No database access              |
| Queries                                            | Read as empty; create nothing                 | Open read-only and run          | Prepare, then run read-only     |
| Inspection (`doctor`, `db report`, `bench export`) | Keep the missing-input result; create nothing | Inspect read-only               | Prepare, then inspect read-only |
| Evidence writers                                   | Create the current schema, then run           | Run without migration           | Prepare, then run               |
| Isolated compare and rank owners                   | One fresh database per attempt                | Reused directories are rejected | Reused directories are rejected |

A schema newer than the binary always fails before writes with
`schema-incompatible`. Install a binary that supports it, and never lower
`PRAGMA user_version`. The [database safety contract](database-safety.md) lists
the commands in each class.

The upgrade from schema 15 commits at most 128 compressed rows per batch and
records its cursor in the same transaction. Malformed timestamps stay NULL. The
upgrade from schema 16 adds one column in a single transaction.

## Deadline ownership

ktx owns every startup, contention, operation, and migration deadline. A
generated callback waits for the ktx result and adds no timer of its own.

| Exhausted wait                  | Attribution                                       |
| ------------------------------- | ------------------------------------------------- |
| ktx process startup             | `runtime-startup-timeout`                         |
| Supported-process coordination  | `database-unavailable` / `coordinator-timeout`    |
| SQLite lock retry               | `database-unavailable` / `sqlite-lock-exhaustion` |
| Requested operation             | `operation-timeout`                               |
| Schema preparation or migration | `migration-timeout`                               |

The first exhausted boundary is authoritative. Adapters must not replace,
duplicate, or relabel it.

## Readiness release budget

A schema release uses one controlled host, one warmup and five measured samples
per workload, and the worst measured value. Any value above its limit blocks the
release. Correctness, interruption recovery, and evidence integrity are separate
gates.

| Metric                       |            Limit |
| ---------------------------- | ---------------: |
| Readiness latency            |    35,322,974 ns |
| Maximum exclusive lock hold  |   560,264,885 ns |
| Journal growth               |     50,000 bytes |
| Aggregate concurrent ktx RSS | 59,130,880 bytes |
| Total completion             |   893,936,754 ns |

The controlled host is `allspark`: AMD Ryzen 7 9800X3D (16 logical CPUs),
32,671,715,328 bytes of RAM, and the repository on Btrfs NVMe. Samples are
pinned to logical CPU 2 with `GOMAXPROCS=1`.

The current passing authority measured `build/ktx`, SHA-256
`f514c778e67c67374198f0e0de5c02ef87d5ec7fa55579d46a0e076aa1fbf14b`,
build version `dev`, maximum schema 17, on Linux 7.3.9-2-cachyos. Its report role is
`current_passing_authority`.

### Fixtures

| Fixture                    |                Size | SHA-256                                                            |
| -------------------------- | ------------------: | ------------------------------------------------------------------ |
| Minimal, current schema    |       180,224 bytes | not fixed                                                          |
| Production, current schema | 3,205,054,464 bytes | `26ecc258596c88cba555843fe5069cd69cc5338d1d9616bccd5d3ba687348a5f` |
| Schema 15 migration        | 3,205,681,152 bytes | `1a7a741c6b958ecdd37acd69d0be9b89653e8f6e505b8a4edf8006762e325362` |
| Schema 16 migration        | 3,206,103,040 bytes | `26c2e642ab6327f5cf127037d533c073250c08086dbc6a82bf6a626a96a5c0e3` |

Generation is deterministic:

- The current fixture starts with one `ktx write`, then adds 3,200 tool calls.
  IDs are `p` plus a 15-character base-26 sequence, payloads are
  `CAST(zeroblob(1000000) AS TEXT)`, and timestamps are
  `1704067200000000000 + i × 19719224757757` for `i = 0..3199`.
- The migration fixtures expand a retained schema 15 database, and the schema 16
  database that v0.1.0 creates, with one source and one compressed row per
  timestamp. Their physical schema is unchanged.

### Workloads

- Current schema: `ktx list --format json`.
- Migration: `ktx list` on a fresh copy while the OpenCode package's hook and
  telemetry callback wait on the same copy, once for each prior schema.
- `strace -y -ttt -e trace=fcntl,flock` measures each exclusive lock, paired by
  locked file. The sample records the longest single hold.
- A 0.5 ms poll measures journal, WAL, and SHM growth and every ktx process.
  Memory is the aggregate concurrent RSS.

### Measure a baseline

The [baseline report](../evidence/schema-readiness/schema-readiness-baseline.json)
keeps every sample. To regenerate it from an isolated root on the controlled
host:

```bash
root=$(mktemp -d)
mkdir -p "$root/home" "$root/data" "$root/config" "$root/cache" "$root/state" "$root/tmp"
for phase in prepare smoke measure; do
  output=()
  [ "$phase" = measure ] && output=(--output docs/evidence/schema-readiness/schema-readiness-baseline.json)
  env -u KTX_DB \
    HOME="$root/home" XDG_DATA_HOME="$root/data" \
    XDG_CONFIG_HOME="$root/config" XDG_CACHE_HOME="$root/cache" \
    XDG_STATE_HOME="$root/state" TMPDIR="$root/tmp" \
    python3 tools/schema_readiness_evidence.py "$phase" \
      --binary ./build/ktx \
      --work-root "$root/work" "${output[@]}"
done
```

The harness needs Linux `/proc`, `taskset`, `strace`, Python SQLite, and GNU
`cp`. It creates only disposable databases below `--work-root`. `prepare`
verifies fixture integrity, hashes, schema, and row counts; `smoke` and
`measure` reuse the fixtures.

## Schema release gate

Prepare the disposable 3.2 GB fixture with the `prepare` phase above, then run
the gate. It is not part of `mage check`.

```bash
env -u KTX_DB \
  KTX_SCHEMA_RELEASE_WORK_ROOT="$root/work" \
  KTX_SCHEMA_RELEASE_REPORT="docs/evidence/schema-readiness/schema-readiness-release.json" \
  mage schemaReleaseGate
```

The gate builds ktx, verifies the schema 15 and 16 fixtures, and measures five
copies of each under concurrent hook, telemetry, and query traffic. It checks
exact evidence after every sample, and kills one schema 15 migration to verify
recovery without a repair migration.

Reports are in `docs/evidence/schema-readiness/`:

| File                                                | Role                                                        |
| --------------------------------------------------- | ----------------------------------------------------------- |
| `schema-readiness-release.json`                     | Current passing authority, replaced only by a complete pass |
| `schema-readiness-release.json.failed.json`         | Immutable earlier failure that the gate verifies by hash    |
| `schema-readiness-release.json.attempt.failed.json` | Latest failed attempt, if any. Never passing authority      |
