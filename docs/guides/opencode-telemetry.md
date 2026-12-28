# OpenCode integration

This guide shows how to connect ktx to OpenCode: install the plugin, see what
it records, and fix common problems. The plugin compresses tool output and
can also record token usage for each model step.

ktx needs OpenCode 2.5.1 or a later stable 2.x. The event types and token
accounting were reviewed at
[v2.6.7](https://github.com/anomalyco/opencode/tree/v2.6.7), and the plugin was
run in 2.5.1 and 2.6.7. ktx stores the OpenCode version of every model step, so
steps from a version that turns out to count differently can be told apart.

OpenCode 1 is not supported any more. The last plugin it loads is
`@jgabor/ktx@0.2.0` (`opencode plugin -g -f @jgabor/ktx@0.2.0`), which still
works with a newer `ktx` binary. ktx benchmarks still run OpenCode 1.18.5, with
their own copy of that plugin in `tools/bench/opencode-plugin`.

All live telemetry comes from OpenCode events. Provider and model identity
either comes from the runtime or is inferred from explicit runtime
configuration, with its source recorded. Provider documentation, pricing data,
and historical provider fixtures add context but are not telemetry.

## Install

ktx for OpenCode is the `@jgabor/ktx` npm package. Its `./server` target
compresses tool output and records model-step telemetry, and its `./tui`
target shows ktx statistics in the sidebar. Both run the `ktx` on the `PATH`
OpenCode starts with.

One entry in the `plugins` list of `opencode.json` or `opencode.jsonc` loads
both targets. `ktx init opencode` adds it:

| Scope   | Command                       | How                                                                  | Config                                                                                    |
| ------- | ----------------------------- | -------------------------------------------------------------------- | ----------------------------------------------------------------------------------------- |
| Global  | `ktx init opencode`           | Runs `opencode plugin add @jgabor/ktx@<version>`                     | `$XDG_CONFIG_HOME/opencode`, falling back to `$HOME/.config/opencode`                     |
| Project | `ktx init opencode --project` | Adds the entry itself, because OpenCode has no command for a project | The project's config file, in its root or `.opencode`; `./opencode.json` when it has none |

The package is pinned to the ktx release you run, so ktx v0.3.0 installs
`@jgabor/ktx@0.3.0`. After you upgrade ktx, run `ktx init opencode` again: it
replaces the older pin. Running it again without an upgrade changes nothing. A
ktx without a release number, such as a `mage build` (`dev`) or an untagged
`go install` (a pseudo-version), installs the unpinned `@jgabor/ktx` and says
so, replacing a release pin. It keeps only one existing checkout folder entry,
the folder `mage install` points OpenCode at. Restart OpenCode after an
install.

If npm has no `@jgabor/ktx` for your release yet, `opencode plugin add` fails to
fetch it. Run `mage install` from a ktx checkout instead, which builds the
package and points OpenCode at the checkout's `plugins/opencode` folder (see
[development](../development.md)).

ktx edits OpenCode's config in one narrow way: it adds its own entry where
OpenCode has no command for it, and removes its own entries (`@jgabor/ktx` with
or without a version, or a folder whose `package.json` names it) before it adds
a different one and for `--uninstall`. That includes entries an OpenCode 1 setup
left in the old `plugin` list, in `tui.json`, and in `cli.json`, where OpenCode 2
copies them. Every other entry, comment and byte of each file stays as it was.
Install also deletes the standalone `plugins/ktx.ts` that earlier ktx versions
generated, globally and in the current project, once the package is in place; a
`ktx.ts` ktx did not generate stays.

If the install fails, for example offline or before the release's package is on
npm, ktx puts every config file back as it was, so an earlier working entry
keeps loading. Only if that restore also fails does it name the files and the
step to do by hand. With an OpenCode it does not support, ktx changes nothing.

Without `opencode` on `PATH`, `ktx init opencode` changes nothing and prints
the steps, for example `opencode plugin add @jgabor/ktx@0.3.0`, after the ktx
entries to remove first and before `rm` for a generated `ktx.ts`. A scope that
already has the right entry is reported as installed, with only the `rm` left
to run.

`ktx init opencode --show` reads the plugin config of both scopes (only the
project with `--project`) and reports ktx's entries, a generated `ktx.ts`,
whether the entries match this ktx, and the `ktx` on `PATH`. It exits 2 when
no scope has a ktx entry. It does not show whether OpenCode loaded the plugin.
`ktx init opencode --uninstall` removes ktx's entries and any generated
`ktx.ts` from both scopes (only the project with `--project`) and exits 2 when
there is nothing to remove. Neither needs `opencode` on `PATH`. A malformed
config file stops every action before anything changes.

If you used the separate `opencode-ktx` sidebar, remove its entry from
`cli.json`; otherwise OpenCode shows two ktx panels.

The server target uses only Node built-in modules, so it runs under Bun, which
OpenCode uses to load plugins, and under Node.

At startup, the plugin finds one `ktx` candidate, resolves it to a canonical
absolute path, and pins that path for every later callback. A later `PATH`
change can't switch it to a different binary. OpenCode usually runs plugins in
a background service, so the `PATH`, `KTX_DB` and other variables that count
are the ones that service started with. Run `opencode service restart` after
you change them.

The server target registers one hook and one event subscription:

| OpenCode API                                                 | Role                                                                                |
| ------------------------------------------------------------ | ----------------------------------------------------------------------------------- |
| `ctx.tool.hook("execute.after")`                             | Sends a completed tool call's text to `ktx hook` for persistence and compression.   |
| `ctx.event.subscribe()` for `session.step.started`, `.ended` | Normalizes model steps and sends optional token evidence to `ktx telemetry record`. |

What the tool hook sends:

- For the shell tool, the command's output. The notice OpenCode puts after it,
  such as `Exit code: 1`, reaches the model unchanged. OpenCode has already cut
  very long output by then, so the original ktx keeps is the output after that
  cut. ktx records the tool as `bash`, the name OpenCode 1 used, so
  `tool = "bash"` routes keep working.
- For other tools, the text parts joined with newlines. Files and images stay in
  place.
- Nothing for a call that failed, or for a call from inside Code Mode, whose
  result goes to a program instead of the model. The program's own result comes
  through as the `execute` tool.

An OpenCode server can have several projects open, each with its own plugin
instance. Every instance records the model steps of its own location only.

Tokens OpenCode reports outside model steps are not recorded: a failed step's
usage, and the usage of session titles and compaction.

For the OpenCode `tool_use` shape it accepts, the wrapper also reads
`part.state.time.start` and `end` as tool-call latency:

- A valid pair that is not reversed is measured runtime evidence in
  milliseconds. Zero counts as measured.
- Missing `state.time` is unknown.
- A partial, non-numeric, or reversed pair is malformed runtime evidence and
  has no numeric latency.

OpenCode plugin tool callbacks, Codex events, and flat wrapper
events don't supply this timing, so their latency stays unknown unless a
supported runtime event supplies it. ktx does not measure elapsed time itself
or reconstruct historical authority.

When OpenCode runs under `ktx run`, the wrapper sets `KTX_SESSION_ID`. The
plugin then does nothing, so the wrapper is the only evidence path. The wrapper
converts identifiable `step_finish` records into the same model-step evidence
contract and still passes the original JSONL through unchanged. Without the
wrapper, the plugin records both. If a model step arrives through both paths,
the stored runtime tuple removes the duplicate. The first accepted row stays
authoritative, and so does its collection provenance.

The plugin sees `KTX_SESSION_ID` only in a server that `ktx run` started. So for
OpenCode 2, `ktx run` adds `--standalone` to `run`, `mini` and the full
interface, and says so on stderr, unless you pass `--standalone` or `--server`.

`ktx run --collection=<16-letter-id> opencode ...` is a separate, explicit
same-population path. stdout stays the wrapper's unchanged JSONL pass-through,
but the OpenCode plugin keeps compressing tool output. The plugin and hook own
the transformed delivery and the append-only source row. The wrapper owns the
session lifecycle and records the model steps. It keeps runtime timing separately, and only after the
hook-owned source resolves to the same session and native source identity. To
keep all run intervals together, reuse the same collection ID across runs.

The collection fails closed on any of these:

- the database target or ingress disagrees
- the ID is invalid
- hook ownership is missing
- correlation is contradictory
- timing is duplicated

Continuity reports every gap between runs, interruption, conflicting boundary,
and missing closure. Missing activity is never treated as coverage.

When this explicit path delivers a lossy artifact with a recovery cue, the
OpenCode plugin acknowledges delivery only after it assigns the hook envelope
output. Metadata that applies only to new deliveries links the delivery to its
collection, wrapper session, trusted OpenCode identity, source,
and first artifact. A later trusted OpenCode bash callback counts as a recovery
attempt only if it runs the exact `ktx read <source-id>` command and has an
explicit exit result. On success, ktx compares the printed text with the
retained original and its content hash. Attempts recorded before `ktx read`
printed text compared the record JSON instead. Byte-exactness is never
inferred from malformed, composed, unlinked, unknown, or failed activity.
Repeated attempts stay separate but share one cue.

On the ordinary unwrapped path, the plugin puts model steps and tool results
into one queue in arrival order. It does not start ktx work for one until the
earlier one finishes. When OpenCode unloads the plugin, it finishes the queue
first. ktx runs in a process group of its own, because OpenCode ends its own
group when it exits and the last model step would be lost. A hook
changes the output the agent sees only after `ktx hook` returns its envelope.
ktx accepts the source evidence in that envelope before it returns any
transformed output.

Benchmark collection runs OpenCode 1.18.5 with the plugin copy in
`tools/bench/opencode-plugin`; the package has no benchmark mode. It does not
reuse `KTX_SESSION_ID`. Instead, it supplies the
exact precreated `KTX_BENCH_SESSION_ID` owner, with a required event interval
and contract. In that mode, the hooks:

- stay active
- never read or write parent-process session files
- serialize every callback
- reject ownership, acknowledgement, or persistence failures instead of failing
  open

A collector-open acknowledgement must carry its allocated global ordinal, which
must be positive. Every event acknowledgement must carry exactly the previous
acknowledged global ordinal plus one. Gaps, backwards values, and values that
are not safe integers fail the callback.

Every callback occurrence gets and keeps one global ordinal, even an exact
duplicate model step. The ledger sorts model steps into three groups:

- Accepted.
- Exact duplicate. It acknowledges success but does not add a second model-step
  measurement.
- Conflicting duplicate. The occurrence is kept and the first measurement is
  preserved, but the interval can no longer be sealed as complete and the
  callback fails.

A failed callback does not leave the serialized plugin queue stuck in a
rejected state, so a later callback can still expose an epoch or global-order
gap.

An unacknowledged callback keeps its original payload, observation time, and
epoch tuple so it can be redelivered unchanged. A retry does not allocate a
second tuple, but an acknowledged duplicate callback still does. Retries keep
the strict global-order checks. They do not repair an interval after later
callbacks expose an ordering gap. Missing or malformed required measurements
are still stored as evidence, but the callback fails instead of acknowledging
them as benchmark-ready.

Before a callback succeeds or tool output changes, acknowledgements and tool
envelopes must also match the exact owner, interval, epoch, epoch ordinal,
normalized kind, native tool-call identity, and contract. A later, sequential
collector epoch marks an explicit restart boundary. Callbacks from an older
epoch that arrive after that boundary make the interval incomplete. The Go side
normalizes callback kinds, and raw callback and error bodies are not retained.

The required event contract `opencode-event-v3` also covers recovery evidence.
After the adapter applies a recovery cue, it acknowledges the delivery against
the same precreated interval and session. A later exact recovery command is
linked only under that owner. Under older required-event contracts, missing cue
rows do not count as a measured zero, so their recovery outcome is unavailable.
Explicit collection ownership keeps its existing database-target and ingress
checks.

## Accepted events

A model-step observation comes from one `session.step.ended` event with this
shape:

```json
{
  "id": "evt_...",
  "type": "session.step.ended",
  "location": { "directory": "/project" },
  "data": {
    "sessionID": "ses_...",
    "assistantMessageID": "msg_...",
    "finish": "stop",
    "cost": 0,
    "tokens": {
      "input": 116,
      "output": 3,
      "reasoning": 2,
      "cache": { "read": 15232, "write": 0 }
    }
  }
}
```

The session, message, and event IDs are authoritative. The part ID ktx stores is
`prt_` and the event ID without its `evt_`, the ID `opencode run --format json`
prints for the same step. Token fields must be non-negative safe JSON integers
no greater than `2^53 - 1`. `cost` must be a non-negative JSON number. An
explicit zero is a measurement, not missing data. Extra fields are ignored, so
new OpenCode metadata does not invalidate the event.

### Cost interpretation

ktx keeps the step's `cost` as reported, without reinterpreting it. For
routine analysis, this is the authoritative runtime-reported cost: the cost
OpenCode reported for the model step. You don't need to know how OpenCode
derived it before you aggregate it, compare it, or describe it as OpenCode's
reported cost. It is not a verified provider invoice or bank charge.

The price-derived estimated cost is a separate value. It multiplies the
complete runtime-observed token fields by the matching retained `prices.json`
rates. Neither value replaces the other. A literal runtime-reported zero stays
zero even when the price-derived estimate is nonzero.

Provider and model come from the `session.step.started` event of the same
message, from `data.model.providerID` and `data.model.id`. If ktx has not seen
that event, provider and model stay absent. A later event does not backfill an
observation that was already accepted.

The benchmark plugin, and `@jgabor/ktx@0.2.0`, read the same values from OpenCode
1's `message.part.updated` event, whose `step-finish` part has the ID, `reason`,
`cost` and `tokens`, and take provider and model from `message.updated`. Those
pinned shapes come from OpenCode's generated
[`EventMessagePartUpdated`, `StepFinishPart`, and `AssistantMessage` types](https://github.com/anomalyco/opencode/blob/v1.18.5/packages/sdk/js/src/gen/types.gen.ts)
and the plugin's typed [`event` hook](https://github.com/anomalyco/opencode/blob/v1.18.5/packages/plugin/src/index.ts).
Those source files are byte-identical to the pinned 1.18.4 versions.

## Identity, deduplication, and ordering

- OpenCode's session, message, and part IDs are native identifiers
  local to OpenCode. ktx does not assume they are globally unique and does not
  use them as ktx record IDs.
- The stored deduplication key is the exact
  `(runtime, sessionID, messageID, part ID)` tuple. The trusted telemetry
  command assigns the canonical `opencode` runtime namespace. Plugin input
  can't set it. Equal native tuples from another runtime stay distinct.
- Runtime version records which contract interpreted the event. It is
  provenance, not identity. Redelivery under a different OpenCode version does
  not create another logical observation. Provider, model, ordinal, ktx session
  ownership, measurements, and capture time are also evidence, not key fields.
- The first valid occurrence is authoritative. Later occurrences from the same
  runtime with equal authoritative evidence are idempotent. On ordinary
  optional paths, a changed ordinal, identity, measurement, field state,
  reason, or runtime-version provenance is reported as a conflict and leaves
  the first row unchanged. A duplicate from the other collection path does not
  replace the first collection provenance. Equality for required benchmark
  collection is covered below.
- Outside required benchmark collection, observed model steps get contiguous
  local ordinals in first-observation order, after duplicates and rejected
  events are removed. The ordinal is local capture order, not a
  provider request number or provider timestamp.
- Observation is not durable acceptance. The plugin sends `telemetry record
--ack` and requires a versioned `ktx.telemetry-ack.v1` response with `ok: true`,
  `durable: true`, and matching normalized evidence, including exact runtime,
  runtime-version, and collection-source provenance. Exit code zero alone is
  not enough, because optional persistence can fail without failing the agent.
  `telemetry record` without `--ack` keeps its quiet, best-effort interface.
- OpenCode 2 delivers each step to the plugin once, so the package does not
  retry a step that ktx did not acknowledge; it says so on stderr. The
  collector rules in the next item apply to `ktx run` and to benchmarks.
- If a write fails or its outcome is uncertain, the collector keeps the first
  normalized payload and local capture time. An identical redelivery retries
  that payload, even when callbacks overlap. A conflict can't replace or add to
  it. An exact database duplicate also acknowledges persistence without adding
  a second measurement. There is no automatic retry loop. Pending evidence and
  late identity associations last only as long as the collector instance. A
  process restart does not recover collector memory that was not yet
  persisted. ktx does not claim that any memory eviction is safe for callbacks
  that arrive arbitrarily late.
- Concurrent callbacks must be serialized at the collector boundary before an
  ordinal is assigned. ktx never infers order from how IDs sort.
- Required benchmark collection orders accepted telemetry by the ledger's
  global callback ordinal. When it checks two occurrences for equality, it
  ignores that allocated ordinal. It still compares the stable runtime tuple
  and every normalized reason, token/cost value and state, provider/model
  value, and runtime-version field. Ordinary optional telemetry keeps its
  existing stricter ordinal comparison.
- These events carry no provider request ID, no retry relationship, and no
  documented one-to-one mapping from model step to provider request. ktx does
  not make them up and does not label a model step as a provider request.

## Rejection and claim boundary

ktx rejects these without recording an observation: malformed JSON,
unsupported event or part types, a missing or non-object `properties`, a
missing or non-object `part`, and blank required IDs or reason.

Once an identifiable model step is accepted, ktx keeps each numeric leaf on
its own:

- A non-negative emitted number, including zero, is `measured`.
- A missing or null value is `unknown`.
- An invalid, negative, non-finite, fractional token count, or unsafe integer
  is `malformed`.

The OpenCode plugin sends these states explicitly. If a `tokens` or
`tokens.cache` container is missing or null, its children are `unknown`. If it
is not an object, its children are `malformed`. This matches how the wrapper
normalizes. Numeric strings are malformed. Integral JSON decimal and exponent
forms use the same safe-integer measurement rules as the runtime's numeric
values. Missing provider/model correlation stays absent. A later identity event
or configured identity does not backfill the accepted source event.

The cache values are token counts the runtime observed for each model step.
They are optional evidence, not raw provider responses. They do not prove
provider requests or request counts, retry identity, provider-internal cache
hits, misses, fills, eviction, isolation, request boundaries, or prefix
composition.

## Current retained cache-observability matrix

The two current OpenCode evidence paths keep different contracts. A field
described as direct below belongs to one observation. Attempt and manifest
context applies to a benchmark run, but it is not source-event evidence.

| Capability                          | Benchmark recorded stream and `model_steps`                                                                                                                                                                                                                                                                                               | Ordinary unwrapped session telemetry plugin                                                                                                                                                                                                                               |
| ----------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Source and version                  | Source is the OpenCode JSONL `step_finish` stream. OpenCode runtime version is attempt/manifest context (`cache_control.runtime_version` and `manifest.identities.opencode`), not a direct `model_steps` field.                                                                                                                           | Persisted observations directly carry `runtime=opencode` and the `runtime_version` the plugin or `ktx run` read from OpenCode, a stable 2.x from 2.5.1. A producer that names no version is OpenCode 1 and is stored as `1.18.5`.                                         |
| Ordinal                             | One-based recorded-stream order of identifiable `step_finish` events after malformed JSON and other event types are skipped. An identifiable step with missing or malformed usage still consumes an ordinal.                                                                                                                              | One-based contiguous first-observation order after structurally rejected events and duplicates are removed. The wrapper applies the same rule. Failed persistence leaves the original ordinal pending for redelivery; it is not a provider request number or timestamp.   |
| Uncached input and cache tokens     | Direct per-step `tokens.input` and `tokens.cache.{read,write}` fields become `uncached_input`, `cache_read`, and `cache_write`. Explicit zero is `measured`; missing or JSON null is `unknown`; malformed is `malformed`. An attempt total is present only when every model step measured that field.                                     | The normalized database row uses the same per-field states. Missing or malformed one field does not erase measured siblings or the model step. Explicit zero remains measured.                                                                                            |
| Cache-control metadata              | Not reported on a `step_finish`; each `model_steps[].control` is empty. Mode, namespace hash, phase, execution order, idle gap, and associated model/provider/variant/runtime version live on attempt `cache_control`, with experiment-wide context in manifest `cache_control`.                                                          | Unavailable: the accepted plugin events and persisted observation have no cache-control field, and there is no attempt/manifest context on this path.                                                                                                                     |
| Provider, runtime, and model        | Optional provider/model are read directly from each stream part. Runtime and runtime version are not direct source-event fields; selected model plus provider/model/runtime-version control context live on the manifest or attempt.                                                                                                      | Runtime/version are assigned directly at ingestion. Provider/model are optional correlated context from the preceding `session.step.started` of the same message; both remain absent without it, and on steps `ktx run` records.                                          |
| Retry and provider-request identity | Unavailable. `step_finish` supplies neither retry metadata nor authoritative provider-request identity; live `model_steps` remains `model_step`. A retained `native_request` schema record is historical/offline compatibility only, not supported collection.                                                                            | Unavailable. OpenCode supplies no provider request ID or retry relationship on these events.                                                                                                                                                                              |
| Retained evidence and inspection    | The raw JSONL stream is retained and hashed; to inspect it, follow `attempts.jsonl` to `artifacts.stream`. Normalized ordered observations are retained in that attempt's `model_steps`; `ktx bench validate <experiment-id>` checks retained artifacts and regeneration under `.ktx/experiments`.                                        | The normalized database observation retains runtime/version and `event_hook` or `wrapper_stream` collection provenance. Raw plugin events are not retained; wrapper bytes remain separately opt-in through `--record-stream`. Use the read-only inspection command below. |
| Incomplete or malformed behavior    | Malformed JSON and non-step events are skipped. An identifiable step is retained while each missing/null/malformed usage leaf is independently `unknown`/`malformed`; incomplete fields suppress only their attempt totals. Malformed optional `model_steps` loaded from `attempts.jsonl` are discarded without invalidating the attempt. | The same identifiable-step and independent-field rules apply. Structurally rejected records produce no row. Recording and persistence failures fail open and may leave no row.                                                                                            |
| Claim limit                         | Values are runtime stream model-step observations. They do not prove provider requests or request counts, provider-request/retry identity, provider-internal cache outcomes, request boundaries, isolation, or prefix composition.                                                                                                        | Values are runtime model-step observations, not raw provider responses. They carry the same claim limits.                                                                                                                                                                 |

## Inspect and verify offline

List retained observations for a ktx session without contacting a provider:

```bash
: "${KTX_TARGET_SESSION_ID:?set this to the ktx session ID to inspect}"
ktx telemetry list --session "$KTX_TARGET_SESSION_ID" --format text
```

From a checkout, run the offline fixture matrix:

```bash
mage opencodeTelemetryFixture
```

The target needs Node 22.18 or newer to run the OpenCode package's TypeScript plugin,
but it needs no network access. It covers accepted, rejected, explicit-zero, missing,
duplicate, wrapped, unwrapped, cross-runtime, migration-failure, and concurrent
behavior. The migration cases include fresh
databases, representative historical schema versions, populated version 4, and
transaction rollback.

## Database migration and failure behavior

Every database-backed telemetry command automatically prepares a supported
older schema before it runs. `telemetry list` opens the database read-only once
it is ready. You don't need to run a migration command first.

Migration keeps unrelated session, tool-call, benchmark, compressed, and
recorded-stream evidence. Existing telemetry values become measured fields and
keep their runtime namespace and runtime-version provenance. They get `legacy`
collection provenance because their original ingress was not stored. Where it
applies, version-7 runtime event rows migrate as accepted model steps. They
can't be reinterpreted as duplicate callback occurrences, because those were
never stored. Existing tool calls get no reconstructed compression
disposition. Statistics report them as `unobserved` until new hook evidence is
retained.

New source and artifact rows each record their producer provenance from a
closed vocabulary. On retry, the first value wins. Existing rows keep NULL
producer provenance, because migration does not guess a command from stored
content. Schema 11 does not rename physical compressed storage or add artifact
kinds.

Migration runs as one SQLite transaction. Invalid legacy provenance, a copy
error, or any other migration failure rolls back the table shape, rows,
associations, unrelated evidence, indexes, and schema version. There is no
automatic downgrade from version 11. Here, rollback means a failed upgrade
leaves the previous database intact, so you can fix the cause and run the
command again. If you may need to roll back to an earlier release, back up the
database file before upgrading.

Failure behavior depends on the command:

- `ktx telemetry record` is optional recording. If opening the database,
  migration, or the insert fails, it prints a diagnostic on stderr, writes
  nothing to stdout, and fails open so the OpenCode operation continues.
- `ktx telemetry list` is read-only inspection. On a database open or schema
  failure, it exits nonzero, prints the error on stderr, and writes no partial
  stdout.

## Troubleshooting

- Run `ktx init opencode --show` to see ktx's entries in the global and project
  config. Finding an entry does not prove that OpenCode loaded it.
- If `--show` warns that the entries do not match this ktx, run
  `ktx init opencode` (or `ktx init opencode --project`) to replace them. If
  both scopes list the package, remove the one you don't want; for the project,
  `ktx init opencode --project --uninstall`.
- If `ktx init opencode` says that your OpenCode is not supported, upgrade
  OpenCode to 2.5.1 or later.
- If `ktx init opencode` fails while running `opencode plugin add`, every config
  file is back as it was. Before a release that includes the
  package, the npm fetch fails; use `mage install` from a checkout.
- Make sure a readable `ktx` is on the `PATH` that OpenCode starts with. If it
  is missing, the plugin reports that it is disabled and registers nothing.
  Reinstall ktx at a stable, readable path, then restart OpenCode and its
  background service (`opencode service restart`).
- Each plugin instance pins one canonical absolute path. Restart
  OpenCode to pick up a new package version. You don't need to reinstall the
  package after replacing the executable or upgrading the database schema.
- Every callback runs the pinned executable. The plugin waits for the ktx
  result and does not add a competing callback timeout.
- Ordinary `ktx run` turns off the plugin on purpose, through
  `KTX_SESSION_ID`, and starts OpenCode with `--standalone` so that the plugin
  sees it. With `--server`, the server's own plugin also handles the run. The explicit `--collection=<id>` mode is the only wrapper
  path that keeps them on. It requires the pinned server plugin and fails
  closed when ownership or correlation is missing.
- Telemetry and tool-hook failures go to stderr and fail open. Tool output stays
  unchanged, and optional telemetry persistence does not fail the OpenCode
  operation. A `database-unavailable` failure prints one bounded diagnostic with
  the callback surface, canonical database path, stable failure class,
  operation phase, elapsed wait, and correction. Other failures keep their
  existing diagnostics.
- If ktx rejects an event shape after an OpenCode upgrade, compare it with the
  pinned version above before you change the contract. Do not infer missing
  token values or provider-request semantics.
