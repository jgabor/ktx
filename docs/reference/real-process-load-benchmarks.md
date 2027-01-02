# Real-process load measurements

`mage loadBench` measures disposable `./build/ktx` processes. It is a
developer-only harness that does not change `ktx bench`, and its timings are
descriptive, not gates. To keep its report with the component report, use
[durable engineering verification](critical-path-performance.md#durable-engineering-verification).

```sh
mage loadBench > real-process-load.json
mage decompressProcessBench > blocked-decompression.json
```

Mage rebuilds `./build/ktx` first. Every warm-up, round, and scenario gets a new
owned database and HOME/XDG root, and each worker gets an explicit `KTX_DB`
below it. The harness rejects a non-empty incoming `KTX_DB` and validates its
fixtures before starting processes.

## Load report

The report has `schema_version: 3`, one warm-up round, and five measured rounds.
It records `started_at`, `finished_at`, `duration_nanoseconds`, the binary path
and SHA-256, the machine, and fixture hashes.

- One-shot `ktx hook` processes run at concurrency 1, 2, 4, 8, 16, and 32. Each
  round also starts a read-only `ktx db report --output -`.
- Sustained `ktx run` streams of eight events are a separate surface.
- The matched `writers-only` and `mixed-agent` workloads start four writer
  streams from one barrier, each submitting eight unique hooks. Exactly 32 hooks
  must complete and reconcile. The mixed workload adds one reader running eight
  reports.
- Both report actual hook p50, p95, p99, and maximum latency, throughput, and
  failure rate. The penalty is the mixed value minus writers-only (reversed for
  throughput), with its percentage of writers-only: zero when both are zero, and
  `null` for a nonzero penalty over zero.
- Each round reconciles expected and persisted tool calls. `retries` counts
  harness duplicate deliveries, and `cumulative_lock_wait_nanoseconds` sums
  `database-unavailable` worker time and deliberate foreign holds.
- `bootstrap_tool_calls` is the unmeasured seed row that gives readers a current
  database.

## Scenarios

- Supported hooks split across canonical and hard-link path-alias paths.
- A foreign held reader, and a foreign held writer.
- `foreign-writer-reader-exhaustion`: a foreign writer outlasting the read-only
  wait.
- Concurrent migrations of a stale-compatible database, with schema and
  integrity checks.
- Duplicate OpenCode hook delivery.
- `supported-process-termination-ownership-recovery`: kill a hook that holds
  writer coordination, then complete a recovery write.
- A `blocked_reader_target`, the blocked-reader case: a 2 MiB `ktx read` is backpressured while a hook
  runs, and the released text must equal the original.

Participants are `supported-ktx` or `foreign-sqlite`. A foreign holder result
never counts as a supported failure. Each scenario has a process timeout and a
reconciliation oracle.

The durable engineering validator rejects mismatches, unexpected supported lock
failures, missing scenarios or agent workloads, failed readers, and duplicate
agent or session identities. It applies no timing threshold.

## Blocked decompression report

`mage decompressProcessBench` writes a separate schema 2 report for one
backpressured 2 MiB `ktx decompress` process and an unrelated hook. It records
whether the hook finished before output was released, hook latency and outcome,
byte-exact output, and source, artifact, disposition, and session
reconciliation. Only `ok` and `database-unavailable` outcomes validate.
