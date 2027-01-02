# OpenCode telemetry

What the [OpenCode plugin](../guides/opencode-telemetry.md) and `ktx run` record
from OpenCode. All live telemetry comes from OpenCode events. Provider
documentation and pricing data are context, not telemetry.

## Plugin hooks

| OpenCode API                                                 | Role                                                          |
| ------------------------------------------------------------ | ------------------------------------------------------------- |
| `ctx.tool.hook("execute.after")`                             | Sends a completed tool call's text to `ktx hook`              |
| `ctx.event.subscribe()` for `session.step.started`, `.ended` | Sends model step token counts to `ktx telemetry record --ack` |

What the tool hook sends:

- Shell tool: the command's output, recorded as `bash`. OpenCode's notice after
  it, such as `Exit code: 1`, reaches the model unchanged. Very long output has
  already been cut by OpenCode, so the stored original is the cut version.
- Other tools: the text parts joined with newlines. Files and images stay in
  place.
- Nothing for failed calls, or calls from inside Code Mode. The program's own
  result arrives as the `execute` tool.

Tool results and model steps go through one queue in arrival order, which is
finished when the plugin unloads. ktx runs in its own process group, so
OpenCode's exit does not lose the last step. Each plugin instance records model
steps for its own location only. Usage from failed steps, session titles, and
compaction is not recorded.

## Model step events

A model step comes from one `session.step.ended` event:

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

- An event without a non-blank event ID, session ID, message ID, and `finish` is
  ignored. Extra fields are ignored.
- The stored part ID is the event ID with `prt_` in place of `evt_`, matching
  `opencode run --format json`.
- Provider and model come from the `session.step.started` event of the same
  message (`data.model.providerID` and `data.model.id`). Without it they stay
  absent, and nothing backfills them later.
- The OpenCode version is stored with each step. `ktx telemetry record` rejects
  unsupported versions, and a producer that names none is stored as `1.18.5`.

Each number is stored on its own:

| State       | Meaning                                                                        |
| ----------- | ------------------------------------------------------------------------------ |
| `measured`  | A non-negative number. Token counts are integers up to `2^53 - 1`. Zero counts |
| `unknown`   | Missing or null, including children of a missing `tokens` or `cache` object    |
| `malformed` | Anything else, including numeric strings and children of a non-object          |

### Cost

The step's `cost` is kept as OpenCode reported it. It is the authoritative
runtime-reported cost, not a provider invoice. The estimate derived from
`prices.json` is a separate value, and neither replaces the other.

### Tool latency

Under `ktx run`, latency comes from `part.state.time.start` and `end` on
`tool_use` events. A valid, ordered pair is measured, missing is unknown, and
partial or reversed is malformed. The plugin hook, Codex events, and flat input
supply no latency. ktx never times calls itself.

## Identity and deduplication

- The deduplication key is `(runtime, sessionID, messageID, part ID)`. The
  runtime is set by ktx, not by plugin input. OpenCode's IDs are not ktx IDs.
- The first accepted row wins, including its collection source. A later differing
  copy is reported as a conflict and changes nothing.
- Ordinals are the local first-observation order. They are not provider request
  numbers, and ktx never infers order from IDs.
- A step counts as stored only after a `ktx.telemetry-ack.v1` response with `ok`,
  `durable`, and matching evidence. Exit code zero is not enough.
- OpenCode delivers each step to the plugin once. The plugin does not retry an
  unacknowledged step, and says so on stderr.

## `ktx run` and collection runs

`ktx run` sets `KTX_SESSION_ID`. The plugin then does nothing, and the wrapper
turns `step_finish` records into model steps while passing the JSONL through
unchanged. If a step arrives through both paths, the key above removes the
duplicate.

`ktx run --collection=<16-letter-id> opencode ...` splits the work:

| Owner   | Records                                                     |
| ------- | ----------------------------------------------------------- |
| Plugin  | Tool call originals, compression, and recovery cue delivery |
| Wrapper | Session lifecycle, model steps, and run timing              |

Reuse one collection ID to keep run intervals together. The run fails closed when
the database or ingress disagrees, the ID is invalid, hook ownership is missing,
correlation is contradictory, or timing is duplicated. Gaps, interruptions,
conflicting boundaries, and missing closure are reported, never counted as
coverage.

When a collected output carries a recovery hint, a later bash call counts as a
recovery attempt only if it is exactly `ktx read <source-id>` with an explicit
exit result. Success means the printed text matches the stored original.

## Benchmark collection

The benchmark image runs the pinned OpenCode 2 version. Benchmark collection is
strict where ordinary telemetry fails open:

- Events are stored one at a time, each with the next global ordinal. Gaps or
  backwards ordinals fail.
- An attempt is complete only when every session that took a model step recorded
  its successful end after the last step.
- An exact duplicate succeeds without a second measurement. A conflicting one
  keeps the first and makes the interval incomplete.
- Missing or malformed required measurements are stored, but the event fails.
- Ownership, acknowledgement, and persistence failures are errors. Recording
  stops at the first failure, which leaves the attempt incomplete.

## Cache observability

| Aspect            | Benchmark stream and `model_steps`                               | Plugin telemetry                          |
| ----------------- | ---------------------------------------------------------------- | ----------------------------------------- |
| Source            | OpenCode JSONL `step_finish`                                     | `session.step.ended` events               |
| Runtime version   | Attempt and manifest context                                     | Stored on each observation                |
| Ordinal           | Order of identifiable `step_finish` events, including bad usage  | First observation order, after duplicates |
| Tokens            | Per step. An attempt total needs every step to have measured it  | Per step, with the states above           |
| Cache control     | On the attempt and manifest, not on steps                        | Not available                             |
| Provider, model   | From the stream part when present                                | From `session.step.started` when seen     |
| Retry, request ID | Not available                                                    | Not available                             |
| Retained evidence | Hashed raw stream and normalized steps, under `.ktx/experiments` | Normalized rows. Raw events are not kept  |

These are runtime observations of model steps. They do not prove provider
requests or request counts, retries, provider-internal cache behavior, request
boundaries, isolation, or prompt prefix composition.

## Inspect and verify

```bash
ktx telemetry list --session <ktx-session-id> --format text
mage opencodeTelemetryFixture   # from a checkout; offline, needs Node 22.18 or newer
```

## Database upgrades and failures

Telemetry commands upgrade a supported older database first, in one transaction
that leaves it unchanged on failure. There is no downgrade, so back up the
database before upgrading if you may need an earlier release.

- `ktx telemetry record` fails open: it prints a diagnostic on stderr, writes
  nothing to stdout, and OpenCode carries on.
- `ktx telemetry list` is read-only. On failure it exits nonzero with no partial
  output.
