# Critical-path performance and availability contract

This contract covers the engineering evidence used to change ktx's critical
path. Timing is descriptive unless an approved gate says otherwise. The only
approved timing gate is [schema readiness](schema-readiness.md#readiness-release-budget).

## Evidence classes

A result in one class does not substitute for a result in another.

| Class                    | Boundary                                                                                                       | Does not establish                            |
| ------------------------ | -------------------------------------------------------------------------------------------------------------- | --------------------------------------------- |
| Component ceilings       | A fixed in-process operation and input, by the [component benchmarks](component-benchmarks.md)                 | Process latency, cost, or concurrency         |
| Real-process latency     | A built `./build/ktx` process to completed output, by the [load measurements](real-process-load-benchmarks.md) | Component ceilings, quality, or cost          |
| Product cost and quality | `ktx bench` evidence with its retained artifacts and scoring                                                   | Local latency or a provider performance claim |
| Concurrency reliability  | A deterministic contention scenario that checks accepted records, retries, and the reported result             | A latency ceiling, cost, or quality           |

## Durable engineering verification

```sh
mkdir -p docs/notes
KTX_ENGINEERING_EVIDENCE_DIR="$PWD/docs/notes/engineering-run" mage engineeringVerify
```

The directory must not exist yet. The target runs `mage componentBench`,
`mage loadBench`, and `mage decompressProcessBench` in separate fresh roots and
writes `component-bench.json`, `real-process-load.json`,
`blocked-decompression.json`, and `manifest.json`. The schema 2 manifest records
start and finish times, duration, and each report's schema version and SHA-256.
The target writes no product SQLite state.

It fails on report validation, on the load harness's correctness,
reconciliation, and supported-lock checks, or on an invalid
blocked-decompression result. It is not a timing gate and is not part of `mage verify`
or CI. Run `mage check` separately.

### Hook-only contention workload

`mage hookContention` runs only `ktx hook` participants, on a fixed 4,096-byte
fixture at concurrency 1, 2, 4, 8, 16, and 32, with one warmup and five measured
rounds per level. Each round uses a fresh database and reconciles source,
session, roll-up, artifact, disposition, and producer counts. Its JSON reports
completions and failures for this workload only. It establishes no general
availability or latency bound.

### Focused read comparison

`tools/readleasecompare` compares ten engineering-evidence directories, baseline
`B` and candidate `C`, in `B-C-C-B-B-C-C-B-B-C` order (policy `read-lease-v2`).
Compare only binaries that print the same `ktx read` output.

```sh
go build -buildvcs=false -o build/readleasecompare ./tools/readleasecompare
./build/readleasecompare --sequence 1 \
  --run B=/tmp/evidence-baseline-1 \
  --run C=/tmp/evidence-candidate-1 \
  --run C=/tmp/evidence-candidate-2 \
  --run B=/tmp/evidence-baseline-2 \
  --run B=/tmp/evidence-baseline-3 \
  --run C=/tmp/evidence-candidate-3 \
  --run C=/tmp/evidence-candidate-4 \
  --run B=/tmp/evidence-baseline-4 \
  --run B=/tmp/evidence-baseline-5 \
  --run C=/tmp/evidence-candidate-5 \
  --output /tmp/read-lease-comparison.json
```

| Gated metric                   | Allowed regression | Baseline noise limit |
| ------------------------------ | -----------------: | -------------------: |
| Focused read median latency    |                 5% |                   5% |
| Focused read allocated bytes   |                10% |                   5% |
| Focused read allocation count  |                10% |                   5% |
| Hook concurrency 1 p50         |                 5% |                   5% |
| Hook concurrency 32 p99        |                10% |                  10% |
| Hook concurrency 32 throughput |                 5% |                   5% |

- The allowance includes measured baseline noise (`1.4826 * MAD / median`).
- Allocation metrics always gate.
- In sequence 1, a timing metric over its noise limit is `inconclusive` and
  permits one fresh sequence.
- In sequence 2, a noisy timing metric inside its allowance is
  `pass_non_authorizing_noisy`: the change may be kept, but no speed claim is
  allowed. Outside the allowance it is a `regression`.
- Hard gates override timing: reconciliation, supported-failure behavior, byte
  identity, stable binary identity, every blocked-reader target, and the
  external gates `read_only`, `absent_database`, `stale_schema`,
  `newer_schema`, `output_failure_recovery`, `termination_recovery`,
  `mage_engineering_verify`, and `mage_check`. Supply each with
  `--gate name=true|false`; `retain` needs all of them.

## Participants and availability

| Participant                  | Commands                                                                                                                                | Required outcome                                                                                                                                                                    |
| ---------------------------- | --------------------------------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Supported writers            | `write`, `compress`, `hook`, `run`, telemetry recording, benchmark collection                                                           | Coordinate each transaction on the database file, then commit or report unavailability after bounded retries. An accepted source is durable, and an exact retry duplicates nothing. |
| Supported read-only commands | `get`, `read`, `list`, `stats`, `decompress`, `bench report`, telemetry inspection, `doctor`, `db report`, retained-artifact inspection | Hold shared ownership while querying read-only.                                                                                                                                     |
| Compatible migrations        | Readiness on any database-backed command, or `ktx db migrate`                                                                           | Own forward transactions. The upgrade from schema 15 is resumable batches with an atomic final publication.                                                                         |
| Mixed-version binaries       | Any binary opening the database                                                                                                         | Never writes a newer schema. Recovery is a newer binary, never a lower version.                                                                                                     |
| Foreign SQLite clients       | Other processes with their own locks                                                                                                    | ktx has no progress guarantee while one holds a lock, and reports unavailability without driver text.                                                                               |

Linux processes use a writer-preferred `fcntl` admission lock plus `flock`
ownership on the database file itself. A waiting writer blocks later readers. No
sidecar file is created, hard links share the lock, and process exit releases
it. BSD and Windows code is retained but unsupported and unverified.

`stats`, `stats summary`, `stats breakdown`, `stats refetch`, `list`, and
`db report` read in short turns, so writers can enter between them:

- A turn ends after 25 ms, checked per row, or at a row or size limit. The
  command then stays unlocked as long as it held the lock.
- A turn that cannot start within 30 seconds fails with no figures.
- Each report describes one database state. If a late compression changes a call
  that has not been read, the report restarts, and fails after five attempts.
  `stats refetch` compares text between turns without holding the lock.
- `db report` and `list` copy rows (text sizes, not text) into memory, so memory
  grows with row count.

### Producer and holder labels

The command that first accepts a source or artifact labels it, from the
invocation and never from content:

| Invocation               | Source label     | Artifact label      |
| ------------------------ | ---------------- | ------------------- |
| `ktx write`              | `write`          | none                |
| `ktx hook`               | `hook`           | `hook`              |
| `ktx run`                | `run`            | none                |
| `ktx compress`           | none             | `compress`          |
| Component benchmark seed | `componentbench` | `componentbench`    |
| Load benchmark seed      | none             | `loadbench-fixture` |

Retries keep the first label. Unattributed rows are `unknown`.

Coordinator-timeout diagnostics name each lock holder's PID, mode, and verified
command: `write`, `compress`, `hook`, `run`, `get`, `read`, `list`, `stats`,
`decompress`, `bench`, `telemetry record`, `telemetry list`, `doctor`,
`db migrate`, or `db report`. Anything unverified is `unknown`.

## Hook acceptance

A hook that can change evidence parses, loads configuration, routes, and
transforms first. It then opens one exclusive window, rechecks the schema, and
commits three times inside it. This is phased durability, not one atomic
transaction. A pre-source rejection or a complete exact retry needs only reads.

| Acceptance             | Commit                                                                         | On failure                                                                               |
| ---------------------- | ------------------------------------------------------------------------------ | ---------------------------------------------------------------------------------------- |
| Source acceptance      | Tool-call row and session roll-up                                              | A pre-source failure is unaccepted: nothing is claimed, and the original output is kept. |
| Artifact acceptance    | Compressed artifact, only after its source. The first one is authoritative.    | The source stays accepted and the original output is kept. An exact retry can finish it. |
| Disposition acceptance | Source-keyed disposition. It may promote to the artifact but never replace it. | The source and artifact stay committed and the original output is kept. A retry is safe. |

Every committed record is durable and retry-safe. One phase does not prove the
next. ktx has no durable spool, so it makes no zero-loss claim for an event
blocked before source acceptance. ktx makes no progress guarantee while a foreign SQLite client holds a lock indefinitely.

A hook has no overall time limit, only these step limits:

| Step                                          | Limit                                         |
| --------------------------------------------- | --------------------------------------------- |
| Full check when opening                       | 2 seconds, at most two attempts               |
| Reading earlier evidence, with the queue wait | 10 seconds                                    |
| Pipeline                                      | The profile's `timeout`, 2 seconds by default |
| Writing evidence, with the queue wait         | 10 seconds                                    |

A final SQLite wait can add up to one second per step. Process start, stdin,
configuration loading, and a running disk sync are unbounded.

## Database-unavailable result

When bounded retries end without an accepted operation, the result is:

- error code `database-unavailable` and process exit `4`;
- canonical `database_path` and `executable_path`;
- `failure_class`: `coordinator-timeout` or `sqlite-lock-exhaustion`;
- `operation_phase`: `open`, `migration`, `source`, `artifact`, `disposition`,
  or `query`;
- in JSON, `elapsed_wait_nanoseconds` and a `correction`;
- in text, the database and an instruction to wait for the other client and
  retry.

Driver lock wording is never shown. The OpenCode plugin validates these fields,
adds `runtime_surface` (`opencode-hook` or `opencode-telemetry`), and emits one
sanitized diagnostic.

## Development verification storage

Each verification run gets a fresh disposable root, and `KTX_VERIFY_ROOT`
rejects database paths outside it. The
[database safety contract](database-safety.md#hermetic-development-and-ci-verification)
owns the setup.
