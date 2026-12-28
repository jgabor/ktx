# ktx CLI Workflows

This derived task summary is not a canonical contract. Project memory owns
intent and scope, implementation and tests establish current behavior, and
public docs/help must remain synchronized contract surfaces. Use this reference
for public commands and routine operator workflows. JSON is the default for
most data-returning commands; request it explicitly in scripts so intent remains
clear.

## Global Surface

```text
ktx [--format text|json] [--quiet|-q] <command> [args]
```

| Command      | Purpose                                                            | Database behavior                                          |
| ------------ | ------------------------------------------------------------------ | ---------------------------------------------------------- |
| `run`        | Wrap an agent process and record events                            | Write-capable                                              |
| `init`       | Install or remove OpenCode, Codex, or Claude Code adapters         | DB-free                                                    |
| `hook`       | Adapter ingress: persist and compress a tool result                | Write-capable                                              |
| `write`      | Persist a flat sidecar tool-call record                            | Write-capable                                              |
| `list`       | List sessions                                                      | Read-only                                                  |
| `get`        | Formatted lookup of tool call or session                           | Read-only                                                  |
| `read`       | Raw JSON lookup of tool call or session                            | Read-only                                                  |
| `compress`   | Explicitly compress one persisted tool call                        | Write-capable                                              |
| `decompress` | Return original bytes referenced by compressed ID                  | Read-only                                                  |
| `config`     | Inspect active profiles and routes                                 | DB-free                                                    |
| `plugin`     | Manage external compression stages                                 | DB-free                                                    |
| `stats`      | Rank residual context or emit window summary and breakdown reports | Read-only                                                  |
| `telemetry`  | Record or inspect optional model-step observations                 | Mixed                                                      |
| `doctor`     | Diagnose an existing database and installation                     | Read-only inspection                                       |
| `db`         | Path, read-only report, and explicit migration                     | Mixed                                                      |
| `prices`     | Inspect or update the models.dev price cache                       | DB-free, network on update                                 |
| `bench`      | Run, compare, validate, replay, and report benchmarks              | Mixed                                                      |
| `optimize`   | Screen configs, explicitly qualify one, inspect/apply/rollback     | Offline DB-free; live isolated owners; retained inspection |

Use `ktx <command> --help` for the syntax and outcomes it documents. Not every
help surface lists all nested flags or exit codes; project docs and this skill
may cover those parts more completely.

## Paths and Precedence

For every command except `run`, `--help` and `--quiet` may appear anywhere before
a standalone `--`, and `--help` only prints help. For `init` and commands with
subcommands, owned options may surround the runtime or subcommand. Value-taking options consume their next token even
when it looks like `--help` or `--format`; use `--name=value` for clarity.
The first standalone `--` ends option handling, and the command still validates
its remaining operands. Boolean flags such as `--help` accept `=false`.
Local `--format` overrides the global format, with the last local value winning;
an empty final format is invalid. Every command rejects arguments it does not use.
A command group without a subcommand, such as `ktx db` or `ktx prices`, does
nothing: it prints its help on stderr and exits `1`. `ktx stats` and
`ktx optimize` do work on their own.

## Output Formats

Commands that print records or reports default to JSON; `--format text` is the
only switch, and there is no `--json`. When you only need to read the result, use
`--format text` for `stats`, `stats breakdown`, `stats refetch`, `doctor`,
`config show`, and `plugin list`: it is usually shorter. Keep JSON for
`stats summary` and for anything a program parses.

Commands that print a raw value, stored bytes, or an ID (`read`, `decompress`,
`compress`, `write`, `hook`, `run`, `db path`, `prices path`) reject `--format`
before and after the command name; after `ktx run`, it belongs to the wrapped
command. Commands that print only a JSON document (`db report`, `bench show`
without `--current-cost`, `bench export`, `bench screen`, and `telemetry` input
commands) reject `--format text`.

## Exit Codes

| Code | Meaning                                                             |
| ---- | ------------------------------------------------------------------- |
| `0`  | Completed                                                           |
| `1`  | Usage error, including an ID of the wrong kind                      |
| `2`  | Not found                                                           |
| `3`  | Conflict with something already stored or in use                    |
| `4`  | Internal error, or a dependency such as Docker is missing or failed |
| `5`  | The database schema is newer than this binary                       |
| `6`  | A check completed and its result is negative                        |

Exit `6` is an answer, not an error: the command worked, so read the reason
instead of retrying it unchanged. One line on stderr says so and gives the reason;
the report on stdout is complete. It comes from `bench validate`, `bench compare`
(also with `--preflight`), `bench rank`, `bench run --replay` and `--replay-file`,
`stats live-validation`, `optimize` when `blocked` or `incomplete`, and `doctor`
when a check fails.

```bash
ktx init --project=false opencode --show --help=false
ktx db path --path=--help
ktx stats --window 30m summary --format json
ktx bench --spec exact-match report
ktx plugin add myfilter cat --description=--format
```

`write` reports exit 4 if it commits evidence but cannot deliver the ID to
stdout. Its diagnostic identifies the committed record/session; this is not a
rollback. Inspect that identity before retrying. Do not invent a new ID to
repeat a committed observation; duplicate tool-call IDs remain rejected.

| Data                    | Default                                                          |
| ----------------------- | ---------------------------------------------------------------- |
| Database                | `$XDG_DATA_HOME/ktx/ktx.db`, falling back under `~/.local/share` |
| Pipeline config         | `$XDG_CONFIG_HOME/ktx/ktx.toml`                                  |
| Price cache             | `$XDG_DATA_HOME/ktx/prices.json`                                 |
| OpenCode global plugin  | `@jgabor/ktx` in `$XDG_CONFIG_HOME/opencode` plugin config       |
| OpenCode project plugin | `@jgabor/ktx` in `./.opencode` plugin config                     |
| Codex plugin            | `ktx@ktx`, managed by Codex (`codex plugin list`)                |
| Claude Code plugin      | `ktx@ktx`, managed by Claude Code (`claude plugin list`)         |

Database path precedence is:

```text
ktx db --path <file> ... > KTX_DB > $XDG_DATA_HOME/ktx/ktx.db
```

The `--path` override belongs to the `db` namespace. Use `KTX_DB` to select a
database for normal commands.

## Configuration optimization

```bash
ktx optimize --format text
ktx optimize show <result-id> --format text
# Only with explicit paid consent and a chosen model:
ktx optimize --live --model provider/name --format text
ktx optimize apply <ready-result-id> --dry-run
ktx optimize apply <ready-result-id>
ktx optimize rollback <ready-result-id>
```

Replace `provider/name`. Offline generated evidence is never apply-ready. Only
`pipeline.default.stages` may change; unrelated settings/routes, unsupported
plugins/stages, or missing routing authority block before paid evaluation.
Built-in proposals preserve unrelated config bytes. A supplied `--candidate` is
one full config. `--config` selects an existing target; without it, effective
config/absence is captured. Mutations cannot retarget and refuse later edits.

Live requires Docker, a prebuilt `ktx-bench` image with pinned runtime/
collector preflight, and `$HOME/.local/share/opencode/auth.json`. The image must
match this ktx: the same release version, or the same clean commit for a local
build. A mismatch prints the build commands on stderr. Assets are embedded, so ktx
itself needs no checkout. The default 24 benchmark launch allowance
includes setup/retries, not provider requests or USD. Five complete qualified
pairs and runtime-token improvement establish only the controlled cohort. Cost
availability is independent; `--pricing-snapshot` is optional. Commands never
prompt; reports include next commands. Exit 0 means `screened`, `ready`, or
`no_change`; inspect eligibility. `blocked` and `incomplete` exit 6 with the reason
on stderr. Errors use exits 1 usage, 2 missing result, 3 conflict, 4 integrity/I/O.

Apply/rollback retries are no-ops. Rollback restores original bytes/mode/group or
absence only when later edits are absent. Rolled-back IDs are retired. Another
cycle uses the current incumbent without rewriting old evidence. Private
archives/recovery live under `.ktx/optimizations`. Checksums are drift checks, not
same-owner authentication; directory leases require cooperating external editors
for full lost-update protection. See the [canonical contract](../../../../docs/guides/pipelines.md#configuration-optimization).

## Adapter Workflows

### OpenCode

```bash
ktx init opencode
ktx init opencode --project
ktx init opencode --show
ktx init opencode --uninstall
```

Install needs OpenCode 2.5.1 or a later 2.x and runs `opencode plugin add
@jgabor/ktx@<version>`, pinned to the running ktx release. OpenCode has no
command for a project, so `--project` adds the entry to the `plugins` list of
the project's `opencode.json` itself. Re-run it after a ktx upgrade to replace
the older pin. A re-run without an upgrade changes nothing. A ktx without a
release number (`dev`, a pseudo-version) installs the unpinned `@jgabor/ktx`
and says so, replacing a release pin; it keeps only an existing checkout folder
entry from `mage install`. If npm has no `@jgabor/ktx` for the release yet, use
`mage install` from a checkout. If the install fails, every config file is put
back as it was. Without `opencode` on `PATH`, install changes nothing and prints
the steps; a scope that already has the right entry is reported as installed.
OpenCode 1 users stay on `opencode plugin -g -f @jgabor/ktx@0.2.0`.

ktx removes only its own entries, including those an OpenCode 1 setup left in
`tui.json` and `cli.json`, before it adds a different one and for `--uninstall`;
other entries and comments stay. Install also deletes the `plugins/ktx.ts` earlier ktx versions
generated, globally and in the current project. `--show` reports ktx's entries,
whether they match this ktx and the `ktx` on `PATH`; `--show` and
`--uninstall` cover both scopes, or the project only with `--project`, and exit
2 when there is nothing. A malformed config stops every action unchanged.

The package's server target:

- Sends completed tool calls to `ktx hook` for persistence/compression. OpenCode
  2's `shell` tool is recorded as `bash`.
- Sends each finished model step to `ktx telemetry record`.

Each callback invokes the pinned binary and adds no outer timeout.

Restart OpenCode and its background service (`opencode service restart`) after
installation. The plugin pins one canonical absolute
binary path for its lifetime. OpenCode telemetry
covers OpenCode 2.5.1 and later stable 2.x, and the pinned 1.18.5 benchmarks;
other versions are rejected.

When `KTX_SESSION_ID` is present, the plugin does nothing and the `ktx run`
wrapper remains the single evidence path. For OpenCode 2, `ktx run` adds
`--standalone` so that the run has a server of its own that sees the variable.

### Codex

```bash
ktx init codex
ktx init codex --show
ktx init codex --uninstall
```

Install runs `codex plugin marketplace add jgabor/ktx` and
`codex plugin add ktx@ktx`, skipping whichever is already present, and keeps
an existing `ktx` marketplace whatever its source. Without `codex` on `PATH` it
prints those commands and exits 0. ktx installs through Codex's CLI and itself
changes only hooks files an earlier ktx wrote into. This needs ktx
v0.2.0 or newer. If Codex installs `ktx@ktx` from a marketplace without a
Codex plugin, it falls back to the Claude Code layout; install then exits 4
without removing earlier hooks, and `--show` warns. Install also exits 4 and
keeps earlier hooks when `codex plugin list` does not show `ktx@ktx` after
`codex plugin add`. The
`ktx@ktx` plugin comes from `plugins/codex` and `.agents/plugins/marketplace.json`;
it holds one `PostToolUse` hook (matcher `.*`) that runs `ktx hook`, and a
`ktx:stats` skill that runs `ktx stats summary` and shows its output unchanged.
Both run the `ktx` on `PATH`. Codex runs the hook only after the user starts a
new session, runs `/hooks` and trusts it; a changed hook needs trust again.
Codex reports the plugin version as `local`; the commit installed from is its
identity. Refresh it with `codex plugin marketplace upgrade ktx` and
`codex plugin add ktx@ktx`.

Install and uninstall also remove hooks that earlier ktx versions merged into
`~/.codex/hooks.json` or `./.codex/hooks.json`, and report each file. Only
exact generated shapes match: a `command` hook with status message
`ktx: recording tool call` running the bare `ktx hook` (optionally with a
numeric `timeout`), or a single shell-quoted canonical absolute path followed by
` hook` or by ` --expect-runtime-sha256 <digest> hook`. Customized hooks,
other programs and unrelated sibling fields stay; a file left empty is deleted.
Files are read before anything changes, so a malformed file stops install with
Codex untouched. If removal fails after the plugin is installed, install exits
4 and names the entry to remove by hand, so ktx does not run twice per call.

On Linux, removal holds an exclusive `flock` on the resolved parent directory
across read, filter, and publication (five-second acquisition limit).
Participating editors must hold the same directory lock for their entire
update; do not lock the replaceable `hooks.json` inode. Ktx stages and syncs a
complete replacement, preserves existing permission bits, and rejects malformed
documents and symlink document targets rather than overwriting them. Ktx checks
document identity, bytes, permissions, modification time, and parent identity
before publishing or deleting; observed external edits abort with retry
guidance. This is not filesystem compare-and-swap: a noncooperating editor can
still race the final check-to-rename/remove window.

`--project` is a usage error. Show reads `codex plugin list` and
`codex plugin marketplace list`, reports the plugin, its marketplace source,
the `ktx` on `PATH`, and any earlier merged hook, and exits 2 when `ktx@ktx` is
not installed or `codex` is missing. It warns when Codex installed the plugin
from a folder other than `plugins/codex`. Uninstall runs
`codex plugin remove ktx@ktx` and `codex plugin marketplace remove ktx` for
whichever is present, removes earlier merged hooks, and exits 2 when there is
nothing to remove. See the [Codex guide](../../../../docs/guides/codex.md).

### Claude Code

```bash
ktx init claude
ktx init claude --show
ktx init claude --uninstall
```

Install runs `claude plugin marketplace add jgabor/ktx` and
`claude plugin install ktx@ktx`, skipping whichever is already present, and
keeps an existing `ktx` marketplace whatever its source. Without `claude` on
`PATH` it prints those commands and exits 0. ktx never edits Claude Code
settings files. The `ktx@ktx` plugin holds one `PostToolUse` hook (matcher
`Bash`) that runs `ktx hook --runtime claude-code` in exec form with no
timeout, and a mod that polls `ktx stats summary` every 10 seconds and shows a
band above the prompt and a `/ktx` pane; its figures cover every runtime, and
an interactive session reopens the pane when it was left open. Both run the
`ktx` on `PATH`. The mod needs ktx v0.1.0 or newer: an older release turns it
off with one line saying to upgrade, and a build without a release version
passes. After installing or upgrading, run `/reload-plugins` in Claude Code.

`--project` is a usage error. Show reads `claude plugin list` and
`claude plugin marketplace list`, reports the plugin, its marketplace source
and the `ktx` on `PATH`, and exits 2 when `ktx@ktx` is not installed or
`claude` is missing. Uninstall runs `claude plugin uninstall ktx@ktx` and
`claude plugin marketplace remove ktx` for whichever is present and exits 2
when neither is. See the
[Claude Code guide](../../../../docs/guides/claude-code.md).

## Wrapper Collection

```bash
ktx run opencode run --format json "prompt"
ktx run --record-stream opencode run --format json "prompt"
ktx --quiet run opencode run --format json "prompt"
```

- Child stdout is scanned line by line, each scanned line is forwarded, and a
  newline is written after it. Output without a final newline can gain one; this
  is not byte-exact passthrough.
- Identifiable tool events become `tool_calls`.
- Identifiable OpenCode model steps become separate session telemetry.
- The session closes after child/output settlement.
- On normal completion, ktx exits with the child's exit code.
- `--record-stream` retains JSONL for `ktx bench run --replay <session-id>`.

Wrapper `--quiet/-q`, `--help/-h`, `--record-stream`, and `--collection=<id>`
work before or after the executable, up to the first `--`. That separator is
removed; every later token is literal child argv. To pass a literal `--` to the
child, supply a second one. For example:

```bash
ktx run --quiet opencode -- --help
ktx run /bin/echo -- --record-stream
ktx run <agent> -- --prompt --quiet
```

The wrapper does not infer child-option arity: without the escape boundary,
`--quiet` in `--prompt --quiet` is still a wrapper flag. Attached child values
such as `--prompt=--quiet` remain intact. `--format` is ktx-owned only before
`run`; after the executable, both it and its value are child arguments (use the
boundary if that value looks like a wrapper flag).

Booleans are bare (true) or attached with `=`; they never consume the next
token, so `ktx run --record-stream false` launches the executable named `false`.
`--quiet` and `--help` accept Go boolean spellings (`true/false`, `1/0`,
`t/f`, `T/F`, `TRUE/FALSE`, `True/False`). Recording accepts only
`true/false/1/0`. Empty or malformed explicit booleans are usage errors. The last
boolean wins, including false overriding an earlier or global quiet flag.
Collection retains its `--collection=<16-letter lowercase ID>` form; duplicate,
empty, or malformed explicit IDs are rejected. These wrapper usage errors and
wrapper help return before database setup or child execution.

### Terminal cancellation

Terminal-mode `ktx run` is supported on Linux and requires readable procfs,
subreaper support, `pidfd_open`, and `waitid(P_PIDFD)`. These capabilities are
normally available on Linux 5.4 or newer, subject to backports and syscall
policy; ktx checks capabilities, not a kernel-version threshold. If required
preparation is unavailable, it returns an explicit `prepare descendant ownership`
error (exit 4) before starting the wrapped child. This is not a DB-free preflight:
session setup can already have occurred. There is no unsafe cleanup fallback.

Terminal mode includes redirected stdin when a controlling terminal remains
available through `/dev/tty`. The wrapper keeps inherited stdin and the caller's
terminal process group, without transferring terminal ownership or changing
termios. It does not send cancellation signals to the caller's shared group.
Instead, it signals the wrapped leader and individually kills and reaps owned
adopted descendants using identity-checked child waits and pidfds. The caller
and unrelated same-group processes are not cleanup targets.

On SIGINT or SIGTERM cancellation, shutdown offers a one-second SIGTERM grace
period before SIGKILL and stdout-reader closure. Terminal descendant settlement
has one additional second; the collector and supervisor settle before session
and continuity closure. Committed evidence remains available, interruption is
reported, and an interrupted run is not published as a complete stream recording.
The wrapper restores its prior subreaper state. These are shutdown budgets, not
a general runtime deadline or containment guarantee for escaped or
privilege-changing work, uninterruptible kernel tasks, or indefinitely blocked
external output sinks.

The terminal capability requirement does not extend to non-terminal runs or
unrelated commands. Without a controlling terminal, the wrapper retains its
separate owned-process-group cancellation path. Non-Linux terminal execution
is unsupported or unverified, not validated portability.

## Inspection

```bash
ktx list --format text
ktx list --format json
ktx get <id> --format json
ktx get <id> --format text
ktx read <tool-call-id>
```

`get` prints the record of a tool call or, failing that, a session. `read`
prints only a tool call's original output, verbatim. Tool-call, session, and
compressed IDs look alike; giving `read`, `get`, `compress`, or `decompress` the
wrong kind is a usage error (exit `1`) that says what the ID is and which command
takes it. An ID that names nothing exits `2`.

## Sidecar Input

```bash
ktx write < tool-call.json
```

For a `tool_call`, the current implementation requires `id`, `tool`, and
`timestamp`. `id` must be 16 lowercase letters (a-z); an ID that is already stored
exits `3` and leaves the first record unchanged. Flat `ktx hook` input follows the
same rule for `id`, which it generates when absent. `session_id` can be resolved from the parent process; a missing
`content_hash` is derived when output is non-empty; `input` and `output` may be
empty. Optional evidence includes `tokens_in`, `tokens_out`, `cost`,
`latency_ms`, `model`, `provider`, `exit_code`, `is_error`, and `runtime`.

For `event_type="session_close"`, `session_id` and `timestamp` are required. The
command prints the affected ID as raw JSON.

Supply only metadata whose authority the sidecar can establish. Explicit
`is_error` is a caller assertion; a runtime, model, or provider label does not
strengthen it. Persisted false is success and true is failure. Missing
`is_error` persists as unknown; non-boolean `is_error` is malformed and rejected
before persistence. `exit_code` is diagnostic only. Let ktx derive
`content_hash` unless the caller independently verifies it. Prefer trusted
adapters or wrappers when native identity is available; flat sidecar identity
has weaker provenance.

For OpenCode 1.18.5 and 2.x, wrapper outcome precedence is terminal error, supported
shell exit, completed result, then unknown. The hook has only supported shell
exit evidence. Trusted schema-conforming Codex 0.144.4 `PostToolUse` occurrence
is success; nested `tool_response` outcome-looking fields are unconstrained and
non-overriding. Nonconforming, untrusted, unsupported, and historical missing
evidence remains unknown.

`ktx hook --runtime claude-code` reads the Claude Code 2.1.304 `PostToolUse`
payload. Trusted occurrences are success, except interrupted results, which are
unknown. The hook records Bash `stdout` and, when the pipeline transforms it,
writes `hookSpecificOutput.updatedToolOutput`: the original `tool_response`
with only `stdout` replaced. Otherwise it writes `{}`. `claude-code` is the only
accepted `--runtime` value; any other, missing, or repeated value is a usage
error before the database opens. In this mode a not-found failure exits `1`,
never `2`, because Claude Code shows hook stderr to the model on exit `2`.

## Compression and Recovery

```bash
ktx compress <tool-call-id>
ktx decompress <compressed-id>
ktx read <source-id>
```

- `compress` prints a new compressed ID as raw JSON.
- `decompress` writes the source tool call's original output bytes verbatim.
- `read` prints the source tool call's original output verbatim and is the
  recovery command used in hook footers.
- `ktx hook` never compresses a shell call whose whole command is `ktx read <id>`,
  `ktx get <id>`, or `ktx decompress <id>`, optionally followed by `2>&1`. Pipes,
  command lists, other redirections, and substitutions compress as usual.
- No stage inverse runs. Reversibility comes from the retained original.

## Stats and Telemetry

```bash
ktx stats --limit 20 --format json
ktx stats summary --window 30m --format json
ktx stats breakdown --window 30m --format json
ktx stats refetch --window 24h --format json
ktx stats live-validation --from <UTC> --to <UTC> --collection <id> --ingress run --candidate keep-ends:73:1 --format json
ktx telemetry list --session <id> --limit 1000 --format json
```

`stats` excludes trivial groups with fewer than two calls or fewer than 50
delivered estimated tokens. `stats summary` accepts positive Go durations such
as `30m`, `24h`, or `72h`. `stats breakdown` uses the same window syntax and
reports bounded delivery groups by safe command dimensions, profile, route,
disposition, and raw-output-size band; it does not include cache telemetry.
`stats refetch` uses the same window syntax and estimates, by profile and by
command, how much cut output was fetched again and the net savings after that.
Summary schema 11 is a compact closed object with window, call totals, estimated
token totals, `prompt_cache_token_hit_rate_pct`, attribution coverage, and
latency evidence. Breakdown JSON schema 5 retains aggregate outcomes and
delivery groups. Both report `replaced_by_runtime`, the calls whose output Claude
Code replaced with its own preview, and leave them out of token totals. Both use the same output-bearing call population, count only
trusted ingress authority as identified, and leave empty coverage null. Summary text renders only its literal fields and
has no separate schema version. `prompt_cache_token_hit_rate_pct` is runtime-reported
cache-read token evidence in percentage units, not a provider request hit rate.
It keeps measured zero as zero; missing, malformed, and not-applicable evidence
stays unavailable with a null value and is never reconstructed. It is
token-weighted across all accepted providers and models under the supported
runtime contract; it is not an average of their percentages. The summary emits no cache buckets, formula, ratio,
identity, cost, or pricing provenance. Latency reports runtime authority,
millisecond units, requested-window measured/unknown/malformed counts, measured
coverage and UTC contributing bounds, and a measured-only distribution. With no
measured values, state is unavailable and bounds and distribution values are null. Retained
schema 6 summaries remain unchanged historical evidence.

`stats live-validation` requires schema 14 and an explicit collection created by
`ktx run --collection=<id> opencode ...`. It reads one half-open `[from,to)`
window, validates the pinned `keep-ends:73:1` controlled artifacts, and reports
delivery, disposition, outcome, distinct-cue recovery, wrapper-run, latency, and
continuity gates. It emits a structured blocked report and exits 6 when any
required population or authority is insufficient. The command is read-only.

Ordinary `telemetry record` is an adapter-facing best-effort write command. It
reports failures without failing the agent operation. Required benchmark
collection is different: callbacks, acknowledgements, interval ownership, and
event order are fail-closed. `telemetry list` is read-only.

## Health, Database, and Prices

```bash
ktx db path
ktx doctor --format json
ktx db report --output -
: "${KTX_OWNED_DB:?set a preconfirmed operator-owned database path}"
ktx db --path "$KTX_OWNED_DB" migrate
ktx prices path
ktx prices update --format json
```

- `doctor` and `db report` automatically prepare a supported older schema, then
  inspect the database read-only.
- `db report` emits JSON report schema 3 over all tool calls. Outcome
  classification and formulas match live stats; percentages use two-decimal
  rounding, malformed values are unknown, and exit codes remain diagnostic.
- `db migrate` is a forward-only diagnostic and rehearsal surface, not a normal
  prerequisite. The example requires the operator to preconfirm ownership of
  the selected target; never substitute the ambient live database for
  development, test, CI, or rehearsal.
- `prices update` performs a network fetch and atomically rewrites the cache.

## Output and Exit Conventions

- `0`: success. Some commands also use `0` for informational drift or degraded
  read-only diagnosis; inspect structured status.
- `1`: usage or input contract error.
- `2`: not found where applicable.
- `3`: conflict.
- `4`: internal, integrity, verification, or hard health failure.
- `5`: schema incompatible on database access.

`ktx run` forwards the child process exit code, so it can return values outside
this ktx error taxonomy. Command-specific help is authoritative for the outcomes
it documents. Write data to stdout and diagnostics to stderr; do not parse human
summaries when structured JSON exists.
