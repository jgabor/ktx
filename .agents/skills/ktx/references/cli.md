# ktx CLI workflows

## Global surface

```text
ktx [--format text|json] [--quiet|-q] <command> [args]
```

| Command      | Purpose                                                   | Database                    |
| ------------ | --------------------------------------------------------- | --------------------------- |
| `run`        | Wrap an agent process and record events                   | Writes                      |
| `init`       | Install or remove OpenCode, Codex, or Claude Code plugins | None                        |
| `hook`       | Adapter input: store and compress a tool result           | Writes                      |
| `write`      | Store a flat sidecar record                               | Writes                      |
| `list`       | List sessions                                             | Reads                       |
| `get`        | Print the record of a tool call or session                | Reads                       |
| `read`       | Print a tool call's original output                       | Reads                       |
| `compress`   | Compress one stored tool call                             | Writes                      |
| `decompress` | Print the original behind a compressed ID                 | Reads                       |
| `config`     | Show profiles and routes                                  | None                        |
| `plugin`     | Manage external stages                                    | None                        |
| `stats`      | Rank delivered context and report windows                 | Reads                       |
| `telemetry`  | Record or list model steps                                | Both                        |
| `doctor`     | Check database and configuration                          | Reads                       |
| `db`         | Path, report, and migration                               | Both                        |
| `prices`     | Show or update the models.dev price cache                 | None; `update` uses network |
| `bench`      | Run, compare, validate, replay, and report                | Both                        |
| `optimize`   | Screen, qualify, apply, and roll back config              | None for the live database  |

Use `ktx <command> --help` for syntax. Not every help page lists every flag.

## Arguments and output

- `--help` and `--quiet` may appear anywhere before `--`, except for `run`.
- Value flags consume the next token even if it looks like a flag; prefer
  `--name=value`. The first `--` ends option parsing.
- A local `--format` overrides the global one. Unused arguments are rejected.
- A group with no subcommand, such as `ktx db`, prints help and exits 1. `ktx
stats` and `ktx optimize` do work on their own.
- Records and reports default to JSON. There is no `--json`.
- `read`, `decompress`, `compress`, `write`, `hook`, `run`, `db path`, and `prices
path` reject `--format`. `db report`, `bench show` without `--current-cost`,
  `bench export`, `bench screen`, and `telemetry` input commands reject
  `--format text`.
- `write` exits 4 if it stores a record but cannot print the ID. The record is
  stored; check it before retrying, and do not reuse the observation with a new
  ID.

## Exit codes

| Code | Meaning                                                             |
| ---- | ------------------------------------------------------------------- |
| `0`  | Completed (may include informational drift or `degraded`)           |
| `1`  | Usage or input error, including an ID of the wrong kind             |
| `2`  | Not found                                                           |
| `3`  | Conflict with something already stored or in use                    |
| `4`  | Internal error, or a dependency such as Docker is missing or failed |
| `5`  | The database schema is newer than this binary                       |
| `6`  | A check completed and its result is negative                        |

Exit `6` is an answer: read the reason on stderr instead of retrying unchanged.
`bench validate`, `compare` (also `--preflight`), `rank`, and replay, `stats
live-validation`, blocked or incomplete `optimize`, and a failing `doctor` use it.
`ktx run` returns the child's exit code, which can be any value.

## Paths

| Data               | Default                                                          |
| ------------------ | ---------------------------------------------------------------- |
| Database           | `$XDG_DATA_HOME/ktx/ktx.db`, falling back under `~/.local/share` |
| Config             | `$XDG_CONFIG_HOME/ktx/ktx.toml`                                  |
| Price cache        | `$XDG_DATA_HOME/ktx/prices.json`                                 |
| OpenCode plugin    | `@jgabor/ktx` in `$XDG_CONFIG_HOME/opencode` or `./.opencode`    |
| Codex plugin       | `ktx@ktx`, managed by Codex (`codex plugin list`)                |
| Claude Code plugin | `ktx@ktx`, managed by Claude Code (`claude plugin list`)         |

Database precedence is `ktx db --path <file>` (db commands only), then `KTX_DB`,
then the default.

## Adapters

### OpenCode

```bash
ktx init opencode [--project]
ktx init opencode --show
ktx init opencode --uninstall
```

- Needs OpenCode 2.5.1 or a later 2.x. Installs `@jgabor/ktx` pinned to the ktx
  release with `opencode plugin add`; `--project` edits the project's
  `opencode.json`. Re-run after a ktx upgrade.
- A `dev` or pseudo-version ktx installs the unpinned package, or keeps a
  checkout folder entry from `mage install`. If npm lacks the release, use `mage
install` from a checkout.
- Without `opencode` on `PATH` it prints the steps. A failed install restores
  every config file.
- ktx removes only its own entries, including old OpenCode 1 entries and the
  generated `plugins/ktx.ts`. `--show` and `--uninstall` cover both scopes (only
  the project with `--project`) and exit 2 when there is nothing.
- OpenCode 1 users stay on `opencode plugin -g -f @jgabor/ktx@0.2.0`.
- Restart OpenCode and run `opencode service restart` afterwards.

The plugin sends completed tool calls to `ktx hook` (the `shell` tool is recorded
as `bash`) and model steps to `ktx telemetry record`. With `KTX_SESSION_ID` set it
does nothing, so `ktx run` stays the only recorder. Guide:
[OpenCode](https://github.com/jgabor/ktx/blob/main/docs/guides/opencode-telemetry.md).

### Codex

```bash
ktx init codex
ktx init codex --show
ktx init codex --uninstall
```

- Runs `codex plugin marketplace add jgabor/ktx` and `codex plugin add ktx@ktx`,
  keeping an existing `ktx` marketplace. Without `codex` on `PATH` it prints the
  commands. Needs ktx v0.2.0 or newer.
- After install, start a new Codex session, run `/hooks`, and trust the ktx hook.
  A changed hook needs trust again.
- The plugin has a `PostToolUse` hook running `ktx hook` and a `ktx:stats` skill.
  Both use `ktx` on `PATH`.
- Install and uninstall remove hooks that earlier versions merged into
  `~/.codex/hooks.json` or `./.codex/hooks.json`, only when they match exactly.
  A malformed or symlinked file stops the change. If removal fails after install,
  exit 4 names the entry to remove by hand.
- Install exits 4 and keeps old hooks if Codex does not list `ktx@ktx` or falls
  back to the Claude Code layout.
- Refresh with `codex plugin marketplace upgrade ktx` and `codex plugin add
ktx@ktx`. `--project` is a usage error.
  Guide: [Codex](https://github.com/jgabor/ktx/blob/main/docs/guides/codex.md).

### Claude Code

```bash
ktx init claude
ktx init claude --show
ktx init claude --uninstall
```

- Runs `claude plugin marketplace add jgabor/ktx` and `claude plugin install
ktx@ktx`. It never edits Claude Code settings. Without `claude` on `PATH` it
  prints the commands.
- The plugin hooks `Bash` calls with `ktx hook --runtime claude-code`, and adds a
  band and `/ktx` pane that poll `ktx stats summary` (needs ktx v0.1.0 or newer).
- Run `/reload-plugins` after installing or upgrading. `--project` is a usage
  error.
  Guide: [Claude Code](https://github.com/jgabor/ktx/blob/main/docs/guides/claude-code.md).

## Wrapper collection

```bash
ktx run opencode run --format json "prompt"
ktx run --record-stream opencode run --format json "prompt"
ktx run --quiet opencode -- --help
```

- Child stdout is scanned and forwarded line by line: CRLF becomes LF and a
  missing final newline is added. It is not byte-exact passthrough. Lines over 64
  MiB are forwarded but not parsed.
- Tool events become `tool_calls`; OpenCode model steps become telemetry.
- The exit code is the child's. A forwarding failure exits 4 and publishes no
  stream recording; stored evidence remains.
- `--record-stream` keeps JSONL for `ktx bench run --replay <session-id>`.
- `--quiet`, `--help`, `--record-stream`, and `--collection=<id>` (16 lowercase
  letters) are ktx flags before or after the executable, until the first `--`.
  Everything after `--` is literal child input. `--format` after the executable
  belongs to the child. Booleans take `=`, never the next token.
- For OpenCode 2, `ktx run` adds `--standalone`.

### Terminal cancellation

Terminal-mode `ktx run` is supported on Linux and requires readable procfs,
subreaper support, `pidfd_open`, and `waitid(P_PIDFD)` (normally Linux 5.4+,
subject to backports and syscall policy). If unavailable, ktx exits 4 with
`prepare descendant ownership` before starting the child; session setup may
already have happened. Terminal mode includes redirected stdin when `/dev/tty` is
available. Non-terminal runs and other commands do not need this.

The wrapper keeps the caller's process group and terminal settings. On SIGINT or
SIGTERM it signals the child and its adopted descendants only, waits one second,
then sends SIGKILL, with one more second to settle. Committed evidence stays, and
no complete stream recording is published. Escaped, privilege-changing, or
uninterruptible processes are not contained.

## Inspection and sidecar input

```bash
ktx list --format text
ktx get <id> --format json
ktx read <tool-call-id>
ktx write < tool-call.json
```

`get` prints a tool call or session record. `read` prints only a tool call's
original output, verbatim, not JSON. IDs look alike: the wrong kind exits 1 and
says which command takes it; an unknown ID exits 2.

A `write` `tool_call` needs `id` (16 lowercase letters), `tool`, and `timestamp`;
a stored ID exits 3. Optional fields include `tokens_in`, `tokens_out`, `cost`,
`latency_ms`, `model`, `provider`, `exit_code`, `is_error`, and `runtime`. A
`session_close` needs `session_id` and `timestamp`. Only send evidence you can
vouch for; see [outcomes](pipelines.md#outcomes). Let ktx derive `content_hash`.

## Compression and recovery

```bash
ktx compress <tool-call-id>      # prints a compressed ID
ktx decompress <compressed-id>   # prints the original bytes
ktx read <source-id>             # the command named in hook footers
```

No stage is inverted; recovery uses the stored original. See
[recovery footer](pipelines.md#recovery-footer).

## Stats and telemetry

```bash
ktx stats --limit 20 --format json
ktx stats summary --window 30m --format json
ktx stats breakdown --window 30m --format json
ktx stats refetch --window 24h --format json
ktx stats live-validation --from <UTC> --to <UTC> --collection <id> --ingress run --candidate keep-ends:73:1
ktx telemetry list --session <id> --limit 1000 --format json
```

`stats summary` reports `prompt_cache_token_hit_rate_pct`, a percentage, not a
provider request hit rate. Field meanings are in
[database and telemetry](database-telemetry.md#stats).
`telemetry record` is best-effort and never fails the agent operation. Do not
start a `--collection` run or migrate an operator database for
`live-validation` without separate permission.

## Configuration optimization

```bash
ktx optimize --format text
ktx optimize show <result-id> --format text
ktx optimize --live --model provider/name --format text   # paid; ask first
ktx optimize apply <ready-result-id> --dry-run
ktx optimize apply <ready-result-id>
ktx optimize rollback <ready-result-id>
```

- Only `pipeline.default.stages` may change. Offline results are never ready.
- Live needs Docker, a prebuilt `ktx-bench` image matching this ktx, and OpenCode
  auth. The 24-launch default is not a request or dollar cap.
- Exit 0 covers `screened`, `ready`, and `no_change`; check `apply_eligible`.
  `blocked` and `incomplete` exit 6.
- Apply refuses if the target changed. Rollback refuses later edits, and a
  rolled-back result is retired.

Details:
[optimization](https://github.com/jgabor/ktx/blob/main/docs/guides/pipelines.md#configuration-optimization).

## Health, database, and prices

```bash
ktx db path
ktx doctor --format json
ktx db report --output -
: "${KTX_OWNED_DB:?set a preconfirmed operator-owned database path}"
ktx db --path "$KTX_OWNED_DB" migrate
ktx prices path
ktx prices update --format json
```

`doctor` and `db report` prepare a supported older schema, then only read.
`db migrate` is forward-only and for diagnosis or rehearsal; never point it at a
database you have not confirmed. `prices update` uses the network.
