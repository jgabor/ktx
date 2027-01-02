# Pipelines, routing, and recovery

Compression is opt-in through `$XDG_CONFIG_HOME/ktx/ktx.toml`. Without it,
output passes through unchanged.

```bash
ktx config show --format json    # profiles and routes in match order
ktx doctor --format text         # config path and validity, unknown stages
ktx plugin list --format text
```

`config show` omits the file path, timeout, and footer setting, so read `ktx.toml`
for those. `doctor` runs no stage or plugin; warnings give `degraded` (exit 0), an
invalid config exits 6, and a valid config does not prove a plugin works.

## Shipped example

```toml
[pipeline.default]
timeout = "2s"
recover_footer = true
stages = [
  "unwrap-result",
  "json-compact",
  "strip-ansi",
  "dedup-blank",
  "normalize",
  "keep-ends:100:50",
]
```

This is an existing risk-bearing example, not a generally safe starting point,
a new default, or a policy change. The product default is passthrough.
`keep-ends` drops content, so enabling it is the operator's choice.

## Built-in stages

| Stage                          | Behavior                                                                          |
| ------------------------------ | --------------------------------------------------------------------------------- |
| `unwrap-result`                | Extract text from a recognized Kagi, Context7, or Codex envelope                  |
| `json-compact`                 | Remove insignificant whitespace from one JSON value or NDJSON                     |
| `json-block`                   | Compact whole-line JSON blocks inside mixed text                                  |
| `strip-ansi`                   | Remove ANSI escape sequences                                                      |
| `dedup-blank`                  | Collapse repeated blank lines                                                     |
| `normalize`                    | Normalize line endings and trim trailing whitespace, preserving outer blank lines |
| `head:N`                       | Keep the first N lines (default 10)                                               |
| `truncate:N`                   | Keep the first N bytes and add a marker (default 4096)                            |
| `keep-ends:N:M`                | Keep the first N and last M lines with an omission marker                         |
| `grep:pattern`                 | Keep matching lines                                                               |
| `grep-v:pattern`               | Remove matching lines                                                             |
| `token-budget:N`               | About N tokens from byte length/4; a long line can be cut mid-line                |
| `replace:pattern::replacement` | Regex replace; an empty replacement removes matches                               |

Put `unwrap-result` first and `json-compact` before line-oriented stages. Unknown
or malformed input to the JSON stages, and invalid regexes, pass through.

## Runtime safety

- A stage that empties non-empty input is discarded; an error or panic passes
  input on; an unknown stage is skipped with a warning.
- The result is kept only when smaller than the input.
- A structure guard replaces broken JSON or NDJSON results with a compact copy of
  the original structure, and adds no footer to it.
- A profile timeout (default two seconds) returns the original. It does not cancel
  or sandbox stage execution: an external stage can continue in the background
  with its normal privileges.

## Outcomes

Stored outcomes have three states: `is_error=false` is explicit success,
`is_error=true` is explicit failure, and NULL or invalid is unknown. `exit_code`
is diagnostic only.

- Explicit failure returns the original output before the pipeline.
- A success route needs explicit success and a failure route explicit failure.
- `any` (the default) includes all three. Unknown may use `any` or the default
  profile, but it is not success.

| Source                            | Outcome                                                                        |
| --------------------------------- | ------------------------------------------------------------------------------ |
| OpenCode wrapper                  | Terminal error, then supported shell exit, then completed result, else unknown |
| OpenCode plugin hook              | Supported shell exit only, else unknown                                        |
| Codex 0.144.4 `PostToolUse`       | Trusted event is success; nested `tool_response` fields cannot override        |
| Claude Code 2.1.304 `PostToolUse` | Trusted event is success; an interrupted result is unknown                     |
| Flat sidecar `is_error`           | A caller assertion; missing is unknown, non-boolean is rejected                |

Untrusted payloads and older records without evidence are unknown. Runtime, model,
and provider labels do not strengthen evidence.

Claude Code hooks use `ktx hook --runtime claude-code`. Route its shell tool with
`tool = "Bash"`. ktx returns compressed `stdout` through `updatedToolOutput` with
other `tool_response` keys unchanged. Background, image, interrupted, and
non-string results, and results with a `persistedOutputPath`, pass through. Any
other `--runtime` value is a usage error, and not-found exits 1 in this mode.

## Recovery footer

`recover_footer = true` adds `ktx read <source-id>` only when compression happened
and the output plus footer is still smaller. The stored artifact has no footer, and
the footer does not affect routing or stages.

`ktx read` prints the original as text. A direct `ktx read`, `ktx get`, or `ktx
decompress` call, optionally with `2>&1`, skips the pipeline. Commands that contain
one among pipes or lists compress as usual.

Keep the footer for `head`, `truncate`, `keep-ends`, `token-budget`, `grep`,
`grep-v`, and external plugins unless loss is accepted.

## Routing

Routes are checked in file order and the first match wins. Unmatched calls use
`default`. Selectors are ANDed, and empty ones match anything.

- `tool`: exact tool name.
- `command_prefix`: raw command prefix.
- `command_regex`: Go RE2, unanchored, over the whole command. Good for keeping
  `AGENTS.md` whole. ktx v0.3.0 and older reject configs that contain it.
- `subcommand`: first token after the executable that does not start with `-`.
- `exit_status`: `success`, `failure`, or `any`. Other values are rejected.
- `profile`: required.

```toml
[pipeline.default]
stages = ["strip-ansi", "dedup-blank", "normalize", "keep-ends:100:50"]
recover_footer = true

[pipeline.git-log]
stages = ["strip-ansi", "normalize", "head:20"]
recover_footer = true

[pipeline.json]
stages = ["json-compact"]
recover_footer = false

[[route]]
tool = "bash"
command_prefix = "git"
subcommand = "log"
exit_status = "success"
profile = "git-log"

[[route]]
tool = "todowrite"
profile = "json"
```

## Tuning

A filter pack is a route plus a profile for one command. Find candidates with:

```bash
ktx stats breakdown --window 72h --format text
ktx stats refetch --window 72h --format text
```

Before tightening a route, check stored originals: errors and counts survive,
needed head, middle, and tail facts survive or can be recovered, and tool calls do
not increase.

## External plugins

```bash
ktx plugin add myfilter /absolute/path/to/filter --description "purpose"
ktx plugin remove myfilter
```

Plugins read stdin and write stdout. They are ordinary commands, not a sandbox or
redaction boundary. `plugin add` and `plugin remove` modify the active plugin
configuration. A plugin named like a built-in replaces it; the last registration
wins.

## Identity and retries

- Trusted OpenCode, Codex, and Claude Code tuples give deterministic source IDs;
  others get a fresh ID.
- Exact retries converge on the first evidence. The first session owner and first
  compressed artifact stay authoritative, and later metadata does not enrich them.
- Changed evidence is a conflict and leaves the first row intact. Never replace
  originals to handle a retry.

Full guide:
[configure compression](https://github.com/jgabor/ktx/blob/main/docs/guides/pipelines.md).
