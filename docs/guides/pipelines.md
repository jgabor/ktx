# Configure compression

Compression is off until you configure it. The file is
`$XDG_CONFIG_HOME/ktx/ktx.toml`, falling back to `~/.config/ktx/ktx.toml`. Without
it, output passes through unchanged.

Related pages: [benchmarking](benchmarking.md) tests a configuration,
[stats](../reference/stats.md) shows what it does on your calls, and
[results](../benchmarks.md) holds measured numbers.

## Quick config

```toml
[pipeline.default]
timeout = "2s"
recover_footer = true
stages = ["unwrap-result", "json-compact", "strip-ansi", "dedup-blank", "normalize", "keep-ends:100:50"]
```

This is the configured example in [`ktx.example.toml`](../../ktx.example.toml).
It is lossy: `keep-ends` drops the middle of long output. Omitted `timeout` is
`2s`, and omitted `recover_footer` is `false`.

Stages run in order, each on the previous stage's output. Unknown configuration
keys are rejected, including misspelled selectors. An invalid `[logs]` section
disables logging without invalidating the pipeline.

Run `ktx config show` to list profiles and routes. It does not show the file path,
timeout, or footer setting.

## Built-in stages

| Stage                          | Effect                                                               | Drops content      |
| ------------------------------ | -------------------------------------------------------------------- | ------------------ |
| `unwrap-result`                | Extract the text from a recognized Kagi, Context7, or Codex envelope | Envelope only      |
| `json-compact`                 | Remove insignificant whitespace from JSON or NDJSON                  | No                 |
| `json-block`                   | Compact JSON blocks inside mixed text                                | No                 |
| `strip-ansi`                   | Remove ANSI escape sequences                                         | Formatting only    |
| `dedup-blank`                  | Collapse repeated blank lines                                        | Blank lines        |
| `normalize`                    | Normalize line endings and trim trailing whitespace                  | Whitespace only    |
| `head:N`                       | Keep the first N lines (default 10)                                  | Yes                |
| `truncate:N`                   | Keep the first N bytes and add a marker (default 4096)               | Yes                |
| `keep-ends:N:M`                | Keep the first N and last M lines, with an omission marker           | Yes                |
| `grep:pattern`                 | Keep matching lines                                                  | Yes                |
| `grep-v:pattern`               | Remove matching lines                                                | Yes                |
| `token-budget:N`               | Cut to about N tokens (byte length/4); a long line can be cut midway | Yes                |
| `replace:pattern::replacement` | Regex replace; an empty replacement removes matches                  | Depends on pattern |

An invalid regex in `grep`, `grep-v`, or `replace` passes input through.

The runner protects every pipeline:

- A stage that empties non-empty input is discarded.
- A stage that errors or panics passes its input on.
- An unknown stage is skipped with a warning.
- The result is kept only when it is smaller than the input.
- On timeout the original is returned. The running stage is not canceled, and an
  external plugin process can keep running with its normal privileges.

## Recipes

| Recipe             | Stages                                                                    | Use when                               |
| ------------------ | ------------------------------------------------------------------------- | -------------------------------------- |
| Sanitize only      | `strip-ansi`, `dedup-blank`, `normalize`                                  | No content may be lost; savings small  |
| Keep ends (start)  | `unwrap-result`, `json-compact`, sanitize, `keep-ends:100:50`             | General use; the configured example    |
| Aggressive head    | sanitize, `head:30`                                                       | Largest cut; loses middle and tail     |
| Lossy and recovery | sanitize, `keep-ends:50:20`, `token-budget:2000`, `recover_footer = true` | Tight budgets                          |
| Build logs         | sanitize, `grep-v:^debug:`, `keep-ends:100:50`                            | Noisy logs whose errors are at the end |

Keep the recovery footer on any profile that drops content. Measure a recipe on
your own work before relying on it; see [results](../benchmarks.md).

## JSON stages

Put `unwrap-result` first, and put `json-compact` before line-oriented stages.

`unwrap-result` changes only a strict, successful, single-text envelope:

- A Context7 object with one `content` text item.
- A Kagi object with that item, `isError: false`, `wrap_result: true` metadata,
  and an identical `structuredContent.result`.
- A Codex `webrun` array with one `input_text` item.

Anything else is unchanged, including malformed or trailing JSON, unknown fields,
errors, empty results, and multiple or non-text items.

`json-compact` removes whitespace without re-marshaling, so member order,
duplicate members, number spelling, and string escapes are preserved. It accepts
one JSON value, or NDJSON where every line is one value. Blank NDJSON lines,
trailing text, and other ambiguous input pass through unchanged.

`json-block` compacts objects and arrays embedded in text. The opening `{` or `[`
must be the first non-blank byte on its line, and only whitespace may follow the
closing delimiter. Inline JSON, scalars, and invalid UTF-8 pass through. An
unclosed block leaves the rest of the input unchanged. Use it in its own profile
and route the command to it:

```toml
[pipeline.json-block]
stages = ["json-block"]
recover_footer = false

[[route]]
tool = "bash"
command_prefix = "example-tool report"
profile = "json-block"
```

After all stages, a structure guard checks recognized JSON. If the result broke a
JSON value, an NDJSON record, or a JSON prefix before a text trailer, the runner
returns a compact rendering of the original structure instead, subject to the
smaller-only rule. No recovery footer is added to a repaired result, because it
would break the JSON.

## Recovery footer

With `recover_footer = true`, compressed output ends with an instruction to run
`ktx read <source-id>`. The output plus footer must still be smaller than the
original. The footer is not stored with the compressed artifact, and it does not
affect routing or which stages run.

`ktx read <source-id>` prints the original output verbatim. `ktx hook` does not
compress a shell call whose whole command is `ktx read <id>`, `ktx get <id>`, or
`ktx decompress <id>`, optionally followed by `2>&1`. Pipes, command lists, other
redirections, substitutions, and environment prefixes compress as usual, so
`ktx read <id> | head` is compressed.

Turn the footer off only for a profile that loses no content:

```toml
[pipeline.json-compact]
stages = ["json-compact"]
recover_footer = false

[[route]]
tool = "todowrite"
profile = "json-compact"
```

## Command-aware routing

A `[[route]]` block sends matching tool calls to a named profile. Rules are
checked in file order and the first match wins, so put specific rules first. A
rule with no conditions matches every call. Calls that match no rule use the
`default` profile, which passes output through when it is not defined.

| Field            | Matches                                                        |
| ---------------- | -------------------------------------------------------------- |
| `tool`           | Exact tool name, case-sensitive                                |
| `command_prefix` | Start of the command string                                    |
| `command_regex`  | Pattern anywhere in the command string                         |
| `subcommand`     | First token after the binary that does not start with `-`      |
| `exit_status`    | `success`, `failure`, or `any` (default; also matches unknown) |
| `profile`        | Required. Names the `[pipeline.<name>]` table                  |

All non-empty conditions must hold. The three command fields never match a call
without a `command` input. Configuration loading rejects a missing profile, an
invalid pattern, and any other `exit_status` value.

Use `subcommand` to match a verb: `git --no-pager log` has the subcommand `log`,
which the prefix `git log` would miss. Use `command_prefix` when the binary is the
signal, such as `ls` or `find`. A prefix is not tokenized, so `git status` also
matches `git status-extra`.

### Matching anywhere in a command

`command_prefix` and `subcommand` only look at the start of the command, so they
miss `cd x && cat AGENTS.md`. Use `command_regex` to keep instruction files
whole:

```toml
[pipeline.full]
stages = []

[[route]]
command_regex = '(AGENTS|CLAUDE|SKILL)\.md'
profile = "full"
```

- Patterns use Go's [RE2 syntax](https://pkg.go.dev/regexp/syntax). Write them in
  TOML single quotes so backslashes survive.
- Matching is case-sensitive and unanchored. `^` and `$` mean the whole command;
  use `(?m)` for lines and `(?i)` to ignore case.
- ktx does not parse shell syntax, so `echo "see AGENTS.md"` also matches. That is
  harmless on a passthrough route and can cut unwanted output on a trimming one.

> ktx v0.3.0 and older reject a configuration that contains `command_regex`:
> `ktx hook` then fails on every call and nothing is trimmed. Upgrade every
> machine that shares the file first.

### Outcomes

A stored outcome is explicit success (`is_error=false`), explicit failure
(`is_error=true`), or unknown. `exit_code` is diagnostic and never controls
routing.

- Explicit failure returns the original output unchanged, before any pipeline.
- A success route needs explicit success, and a failure route explicit failure.
- Unknown can use an `any` route or the default profile. It is not success.

| Source                                 | How the outcome is decided                                                                   |
| -------------------------------------- | -------------------------------------------------------------------------------------------- |
| OpenCode wrapper (`ktx run`)           | Terminal error, then supported shell exit, then completed result, else unknown               |
| OpenCode plugin hook                   | Supported shell exit only, else unknown                                                      |
| Codex 0.144.4 `PostToolUse`            | A trusted, schema-conforming event is success; nested `tool_response` fields cannot override |
| Claude Code 2.1.304 `PostToolUse`      | A trusted event is success; an interrupted `tool_response` is unknown                        |
| Flat sidecar `is_error`                | A caller assertion; missing is unknown, and a non-boolean is rejected                        |
| Older records without outcome evidence | Unknown; never rebuilt from exit codes or output                                             |

An untrusted or nonconforming payload is unknown.

For Claude Code, the hook is `ktx hook --runtime claude-code` and its shell tool
is `Bash`, so routes use `tool = "Bash"`. ktx returns compressed text through
`updatedToolOutput`, replacing only `stdout`. See
[what gets compressed](claude-code.md#what-gets-compressed).

### Filter packs

A filter pack is a route plus a profile for one command. `replace` handles what
`grep` cannot, such as shortening repeated path prefixes or redacting values:

```toml
[pipeline.find]
stages = ["strip-ansi", "normalize", "replace:/home/user/project/::./", "head:50"]

[[route]]
tool = "bash"
command_prefix = "find"
profile = "find"
```

To pick targets, run `ktx stats`, which ranks tool and command groups by
delivered tokens. Run `ktx stats refetch` before tightening a profile: it shows
how much cut text agents fetched again. See
[stats](../reference/stats.md).

## External plugins

```bash
ktx plugin add myfilter /absolute/path/to/filter --description "purpose"
ktx plugin list --format text
ktx plugin remove myfilter
```

A plugin reads bytes on stdin and writes the result to stdout. Use its name as a
stage. Plugins run as ordinary commands with no sandbox, so treat the
configuration as executable code. A plugin named like a built-in stage replaces
it, and the last registration wins.

## Read-only pipeline diagnostics

`ktx doctor --format json` (or `text`) checks the configuration along with the
database. It reports the config path and whether the file is absent, valid,
invalid, or inaccessible, plus each route, profile, and stage. It runs no stage or
plugin and changes no configuration.

| Finding                                                                   | Result                |
| ------------------------------------------------------------------------- | --------------------- |
| Absent or empty config                                                    | Valid passthrough     |
| Unknown stage, bad built-in argument, shadowed built-in, duplicate plugin | `degraded`, exit 0    |
| Invalid or inaccessible config                                            | Error finding, exit 6 |

A valid configuration does not prove that a plugin exists or works. Supported
older database schemas are prepared automatically; see the
[database safety contract](../reference/database-safety.md).

## Configuration optimization

```bash
ktx optimize --format text              # offline: no model calls or config writes
ktx optimize show <result-id> --format text
```

`ktx optimize` screens up to two built-in proposals, which add JSON compaction or
sanitization to your current config, and at most one full config given with
`--candidate proposal.toml`. `--config` picks the target file; the default is your
effective user config, even when none exists. Offline results are never ready to
apply.

Only `pipeline.default.stages` may change. Screening blocks, before any paid
launch, when:

- A proposal changes anything else, or needs a plugin or unknown stage.
- The default profile, or a routed profile that a test call reaches, uses a stage
  outside the allowlist, including regex stages.
- A command or other-tool route would capture a controlled test call.
- The config has an outcome route.
- The target cannot be replaced exactly: symlinked file or parent, extra hard
  links, another owner, or setuid, setgid, or sticky bits.

Limits: 8 KiB per test case, 64 KiB per config, 16 profiles and 16 routes, 32
stages per profile, and numeric stage arguments up to 1,048,576.

### Explicit controlled live qualification

```bash
ktx optimize --live --model provider/name --format text
# Optional: --variant name --max-attempts 14..64 --pricing-snapshot prices.json
```

This calls a model and can cost money. It needs Docker, an OpenCode
[login file](benchmarking.md#login) at
`$HOME/.local/share/opencode/auth.json`, and a prebuilt `ktx-bench` image running
the pinned OpenCode 2 version. Optimize never builds an image or picks a model.

The image must come from the same source as your `ktx`. For a release installed
with `go install github.com/jgabor/ktx/cmd/ktx@vX.Y.Z`, build from that tag in a
clean clone:

```bash
git clone --depth 1 --branch vX.Y.Z https://github.com/jgabor/ktx ktx-vX.Y.Z
docker build -f ktx-vX.Y.Z/Dockerfile.benchmark -t ktx-bench ktx-vX.Y.Z
```

For a build from a checkout, use `go install ./cmd/ktx` or `go build -o build/ktx
./cmd/ktx` from a clean tree and build the image from the same commit. ktx refuses
a binary built from modified source, and one that records neither a release nor a
commit, such as a `mage build` binary. Images from v0.3.0 and older report `dev`
and must be rebuilt.

The test task, corpus, and scoring are embedded in ktx. The default allowance is
24 agent launches, including warmups and retries; a clean run needs 14. It is not
a limit on provider requests or dollars. Each attempt has a 10-minute timeout.

A result is `ready` only with valid archives, passing quality on both arms, a
candidate full-pass rate no lower than the baseline's, at least five complete
pairs, and fewer runtime input, output, and reasoning tokens per correct task. It
describes that controlled test, not your workload. Without usable rates, cost
estimates are unavailable, not zero
([cost selection](benchmarking.md#cohort-cost-selection)).

### Apply and roll back

```bash
ktx optimize apply <ready-result-id> --dry-run
ktx optimize apply <ready-result-id>
ktx optimize rollback <ready-result-id>
```

Apply writes only when the target still matches the captured original, and keeps
its mode and group. Rollback restores the original bytes, or removes a file that
did not exist, and refuses if the file changed after apply. Both are safe to
retry. A rolled-back result is retired; run `ktx optimize` again.

Results are stored in `.ktx/optimizations/<result-id>` under the working
directory. Treat them as sensitive. Checksums detect drift, not tampering by the
owner. External editors are not locked out during the final write.

### Outcomes and exits

| Outcome      | Meaning                                          | Exit |
| ------------ | ------------------------------------------------ | ---- |
| `screened`   | Offline checks passed; qualify live before apply | 0    |
| `ready`      | Qualified improvement; preview, then apply       | 0    |
| `no_change`  | No qualified improvement                         | 0    |
| `blocked`    | Unsupported change or missing prerequisite       | 6    |
| `incomplete` | Interrupted or exhausted; do not apply           | 6    |

Exit 0 does not mean you can apply; check `apply_eligible`. `ktx optimize show`
exits 0 for any stored outcome. Errors exit 1 (usage), 2 (missing result), 3
(apply conflict), or 4 (I/O or integrity).
