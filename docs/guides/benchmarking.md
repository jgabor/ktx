# Benchmarking

How to replay recorded sessions and compare compression pipelines. Results live in
[benchmark results](../benchmarks.md). To change your own configuration, see
[configure compression](pipelines.md).

> `ktx bench compare` and `ktx bench rank` use the network, call a provider, and
> can cost money. Experiment archives can contain source code, prompts, outputs,
> databases, and secrets. Review a copy before sharing anything.

## Commands

| Command                                        | Effect                                                   |
| ---------------------------------------------- | -------------------------------------------------------- |
| `bench compare --preflight`                    | Check the setup; no model calls, archive, or database    |
| `bench compare`, `bench rank`                  | Paid live run; creates an archive and isolated databases |
| `bench list`, `show`, `validate`               | Read archives; no database                               |
| `bench summarize`                              | Rewrite an archive's `summary.json`; no database         |
| `bench screen`                                 | Screen configs offline                                   |
| `bench run <agent> <model> <task> --spec <id>` | Paid single run, stored in the database                  |
| `bench run --replay <session-id>`              | Replay a recorded session from the database              |
| `bench run --replay-file <path>`               | Verify a fixture offline; no database                    |
| `bench report`, `bench export`                 | Read the database                                        |
| `bench agent --capabilities`                   | Report the image's collector support                     |
| `bench corpus generate`                        | Rewrite the test corpus                                  |

Each command's `--help` lists its flags and registered IDs. Specs, tasks, and
pipelines are selected by those IDs, never by path or version. Experiments are
selected by experiment ID.

## Canonical benchmark workflow

```bash
./build/ktx bench compare --preflight --build --spec prompt-cache-token-hit-rate --task crossfile-nav --format json

./build/ktx bench compare \
  --spec prompt-cache-token-hit-rate \
  --model openai/gpt-6-luna \
  --variant high \
  --task crossfile-nav \
  --baseline passthrough \
  --candidate conservative-a \
  --cache-control observed \
  --warmup 1 \
  --rounds 5

./build/ktx bench list
./build/ktx bench show <experiment-id>
./build/ktx bench validate <experiment-id>
./build/ktx bench summarize <experiment-id>
./build/ktx bench validate <experiment-id>
```

Validate again after `summarize`, because it rewrites the derived summary.

To compare several candidates against one baseline:

```bash
./build/ktx bench rank \
  --spec recovery-aware-comparison \
  --model openai/gpt-6-luna \
  --variant high \
  --task crossfile-nav \
  --baseline passthrough \
  --candidate conservative-a,keep-ends-mid
```

## Specs

`--spec` is required for live runs.

| Spec                          | Methodology                      | Attempt schema | Summary schema | Headline                        |
| ----------------------------- | -------------------------------- | -------------- | -------------- | ------------------------------- |
| `exact-match`                 | `v8-exact-match`                 | 3              | 8              | Exact answer match              |
| `prompt-cache-token-hit-rate` | `v6-prompt-cache-token-hit-rate` | 3              | 5              | Prompt-cache token hit rate     |
| `recovery-aware-comparison`   | `v7-recovery-aware-comparison`   | 3              | 7              | Runtime tokens per correct task |

All write manifest schema 2. Archives from earlier methodologies, schemas, or
OpenCode versions do not validate. `list` and `show` can still read their
metadata, which is not validation. ktx never rewrites or deletes them.

## Pipelines

Configs are in `tools/bench/pipelines/`. The defaults are `passthrough` as
baseline and `conservative-a` as candidate for `compare`.

| Pipeline ID              | Stages after `strip-ansi`, `dedup-blank`, `normalize` | Notes                          |
| ------------------------ | ----------------------------------------------------- | ------------------------------ |
| `passthrough`            | No stages at all                                      | Baseline                       |
| `sanitize`               | None                                                  | No content loss                |
| `keep-ends-mid`          | `keep-ends:100:50`                                    | Wide window                    |
| `conservative-a`         | `keep-ends:50:20`, `token-budget:2000`                | Lossy, no recovery             |
| `conservative-a-recover` | `keep-ends:50:20`, `token-budget:2000`                | Same, with the recovery footer |
| `aggressive-head`        | `head:30`                                             | Loses middle and tail          |
| `aggressive-keep-ends`   | `keep-ends:30:10`                                     | Narrow window                  |

`rank` without `--candidate` runs `sanitize`, `keep-ends-mid`, `conservative-a`,
`conservative-a-recover`, and `aggressive-head`.

## Tasks

Tasks are in `tools/bench/tasks/*.toml`. Each plants facts and scores how many the
answer returns. No model judges an answer.

| Task ID               | Skill     | Token band | Tests                                    |
| --------------------- | --------- | ---------- | ---------------------------------------- |
| `crossfile-nav`       | navigate  | 100-200k   | Coverage across files; the main task     |
| `fact-midfile`        | read      | 30-60k     | Loss in the middle of a file             |
| `log-tail-error`      | bash      | 40-80k     | Errors at the end of a log               |
| `ephemeral-midfact`   | bash      | 20-80k     | Facts only in tool output, then recovery |
| `structured-diff`     | bash      | 30-80k     | JSON structure and a code diff           |
| `grep-noise`          | find      | 40-80k     | A single match in noise                  |
| `failure-passthrough` | bash fail | 1-10k      | stderr of a failing command              |

A result supports claims only for the task and protocol that produced it. To
explain a `crossfile-nav` result, run the smaller tasks.

Each attempt mounts only the task's listed corpus files, so agents cannot read the
answers. A task with `workspace_mode = "repo"` gets a repository snapshot without
the answer keys, which include this page.

`ktx bench corpus generate` rewrites `tools/bench/corpus/`. Keep the corpus and
task facts in sync, then run `mage check`.

## Running a comparison

### Preflight and image

The generic preflight returns before task loading. It needs no auth or model. With
`--build` it also builds the image, which can use the network and change the
Docker cache. Normal runs preflight automatically before reading auth.

`Dockerfile.benchmark` runs the pinned OpenCode 2 version and installs the ktx
binary and the OpenCode plugin from one commit: the published plugin with an
event collector around it. Preflight rejects an image that lacks collector
support or whose plugin differs from the binary or your checkout. A dirty tree is allowed; the archive records it. Each run resolves
the image once to its `sha256:` ID and uses it for every attempt.

A plain `docker build` reads the commit from the context's `.git`. Use
`bench compare --build` in a git worktree, which passes the commit as build
arguments.

### Login

Live runs need an OpenCode login file. `--auth` names it; the default is
`~/.local/share/opencode/auth.json`, which OpenCode 1 wrote. OpenCode 2 keeps
logins in its database, so export the one you need:

```bash
(umask 077; opencode auth export openai > login.json)
ktx bench compare --auth login.json ...
```

The file holds secrets; delete it afterwards. Each attempt starts from the same
file, so log in again before exporting if the access token would expire during the
run. ktx does not copy the file into the archive.

### Options

| Flag                                     | Default               | Effect                                           |
| ---------------------------------------- | --------------------- | ------------------------------------------------ |
| `--warmup N`                             | 1                     | Setup attempts per side (compare only)           |
| `--rounds N`                             | 5                     | Measured attempts per side                       |
| `--max-attempts N`                       | 24 for `rank`         | Attempt budget per comparison                    |
| `--attempt-timeout`                      | 10m compare, 15m rank | Per attempt                                      |
| `--termination-grace`                    | 30s                   | Before a kill                                    |
| `--cache-control`                        |                       | `observed`, `auto`, or `isolated` (compare only) |
| `--pricing-snapshot`, `--pricing-sha256` |                       | Pin the price file (compare only)                |
| `--runtime-config`                       |                       | Register a model (compare only)                  |

`--pricing-snapshot` copies the exact bytes into the archive. `--pricing-sha256`
requires a recorded identity. Preflight validates both.

`--runtime-config <file.json>` may contain only `provider.openai` with
`npm: "@ai-sdk/openai"` and the one model named by `--model`. `{env:...}` and
`{file:...}` references, other settings, plugins, and project `opencode.json` are
rejected, as are exported logins and `wellknown` auth entries.
[This example](../../tools/bench/fixtures/opencode-model-registration.json) shows
the format. The file is retained verbatim, so keep
the archive private. It requires `--cache-control observed` for cache-aware runs.

### Trial phases and cache control

Cache-aware runs use methodology v6, summary schema 5, and `cache-reuse-v2`. Each
side runs one `cold_observation`, then `warmup`, then `measured_warm` attempts.
Only `measured_warm` counts toward headline figures. Measured cycles alternate
order, and fewer than five is labeled `exploratory`.

`--cache-control isolated` fails before any agent call, because no OpenCode
adapter proves isolation. `auto` records `observed`. Phase names describe a
trial's role and do not prove a cache hit or miss.

### Interrupts

On SIGINT or SIGTERM, `compare` and `rank` stop scheduling and clean up their
processes and containers. If cleanup fails, the run stops and names the container;
inspect it before starting again. A timed-out attempt is retained and can be
retried within `--max-attempts`. Interrupted archives can be incomplete.

## Metrics

All metrics come from retained evidence: `manifest.json`, `attempts.jsonl`, raw
streams, and attempt databases.

An attempt is **evaluated** when it completed, has a linked session and a complete
stream, and made at least the task's minimum tool calls.

| Metric                           | Definition                                                   |
| -------------------------------- | ------------------------------------------------------------ |
| `score`, `full_pass`             | Matched facts divided by total facts; full pass is 1.0       |
| `tokens_in`, `tokens_out`        | Summed over model steps, plus reasoning                      |
| `cache_read`, `cache_write`      | Runtime-reported cache tokens summed over model steps        |
| `total_logical_input`            | `tokens_in + cache_read + cache_write`, when all are present |
| `tool_call_count`                | Tool-call rows owned by the attempt                          |
| `cost`                           | Runtime-reported cost, kept as reported, including zero      |
| `estimated_api_cost`             | Estimate from the retained price snapshot; may be null       |
| `full_pass_rate`                 | Share of evaluated attempts that fully pass                  |
| `expected_cost_per_correct`      | Mean reported cost divided by `max(full_pass_rate, 1e-9)`    |
| `estimated_api_cost_per_correct` | The same, with estimated cost                                |
| `tool_call_inflation`            | Candidate mean tool calls divided by baseline                |

Each metric is reported as `count`, `values`, `min`, `p25`, `median`, `mean`,
`p75`, `max`, and population standard deviation. Baseline and candidate are paired
by cycle. Outliers beyond 1.5 interquartile ranges are flagged but never removed.
Samples under five are `exploratory`.

The estimate prices uncached input, cache reads, cache writes, output, and
reasoning separately, for each model step at its own context tier. Reasoning uses the output rate when no reasoning rate
exists. It is null when a needed rate or token field is missing. Run
`ktx prices update` if the local price cache lacks the model.

| Signal                        | Likely cause                             |
| ----------------------------- | ---------------------------------------- |
| Tool-call inflation above 1   | The agent fetched output again           |
| Middle fact missed, head kept | `head:N` or the window is too narrow     |
| Tail fact missed              | The kept tail is too small               |
| `failure-passthrough` missed  | Failure output was compressed or dropped |

### Recovery-aware comparison

First screen configs offline over one frozen set of outputs:

```bash
ktx bench screen --population <json> --config <ktx.toml> --anchor-config <ktx.toml>
```

Repeat `--config` for more candidates. The anchor advances only when it saves
bytes and passes every controlled fact, followed by at most two others in order of
savings. Screening calls no model, opens no database, rejects external plugins,
and leaves content and paths out of its report. A population call may include up
to 64 KiB of `input` JSON for route matching.

Then run the shortlist live. Correctness is a gate. Among arms that pass, the
primary outcome is total runtime tokens per correct task. A missing token field
makes that outcome unavailable.

A recovery needs a delivered footer and a later exact `ktx read <source-id>` in the
same attempt. The summary also reports cue-follow coverage, repeated recoveries,
total tool calls, and exact repeated calls. With no delivered cues, the follow
rate is unavailable, not zero.

### Prompt-cache comparison

The hit rate is `sum(cache_read) / sum(uncached_input + cache_read +
cache_write)` over an attempt's model steps. The summary reports both means, the
percentage-point difference, pair count, interval, quality, and blockers. It
accepts a candidate only when quality is preserved and its paired estimated cost
per correct task is strictly lower after rounding to six decimals. `accepted:
false` is still a valid result.

The [cache-reuse metric contract](../reference/cache-reuse-metric-contract.md)
defines the terms. These figures are runtime-reported. They support no
significance, causal, or provider-internal claim about hits, misses, eviction, or
isolation.

## Cohort cost selection

One cost basis is chosen for the whole comparison or ranking, not per pair or arm.

| Evidence across all required observations                      | Basis                   | Reason                                      |
| -------------------------------------------------------------- | ----------------------- | ------------------------------------------- |
| Reported USD complete and valid, with at least one positive    | Runtime-reported        | `reported_complete_positive`                |
| Reported all zero, and complete comparable estimates           | API-equivalent estimate | `reported_uniform_zero`                     |
| Reported missing or invalid, and complete comparable estimates | API-equivalent estimate | `reported_incomplete` or `reported_invalid` |
| Neither source covers the cohort                               | Unavailable             | As above, with `estimate_reason`            |
| No observations                                                | Unavailable             | `empty_cohort`                              |

`estimate_reason` is `estimated_incomplete` or `estimated_incomparable`.

- Unknown cost is never zero. Unavailable cost produces no cost winner.
- A positive subtotal is not complete coverage.
- Estimates need all five token fields on every model step and retained,
  hash-checked pricing for the same model. Current prices are never consulted.
- Neither source proves an invoice charge, and no invoice, subscription, access
  mode, or billing proof is required.
- Missing pricing makes cost unavailable. Pricing that is claimed but missing,
  altered, or for another model is an integrity error.

Judge four things separately: artifact validity, cost availability, target
success, and recommendation eligibility. `bench validate`'s `valid` includes
`target_met`, so also read `attempt_checks`, `summary_structural_valid`,
`summary_byte_match`, and `methodology_reasons`.

### Current views

Older summary fields such as `expected_cost_per_correct` use reported cost only.
The selected cost is added beside them without rewriting archives:

```bash
./build/ktx bench show --current-cost <experiment-id> --format json
./build/ktx bench rank --current-cost <campaign-id> --format text
./build/ktx bench report --current-cost <row-id>
```

`rank --current-cost` takes a campaign ID, needs every retained pair archive, and
writes nothing. Live `compare`, `summarize`, and `rank` output add the same fields
(`cost_selection`, `selected_cost`, `current_acceptance`, `current_ranking`).
"Current" means the current selection rule, not today's prices, and it does not
requalify old runs. `bench report` has only stored costs, so it selects reported
cost or nothing.

## Archives and validation

Archives are stored in `.ktx/experiments/<id>`.

| File               | Content                                  |
| ------------------ | ---------------------------------------- |
| `manifest.json`    | Task, model, pipelines, image, commit    |
| `attempts.jsonl`   | One record per attempt                   |
| `summary.json`     | Derived summary                          |
| `pricing.json`     | Price snapshot used for estimates        |
| `opencode-plugin/` | The package files that ran               |
| Per-attempt files  | Streams, stderr, database, and workspace |

Validation checks the package hash and commit, the captured pipeline configs, and
that the summary regenerates byte for byte. Regeneration reads streams and
databases, not copied counters. A repeated attempt identity with different facts
is an error. Each attempt database has one owner and one closed, complete event
interval; a missing, partial, reordered, or mismatched event fails validation.

Archive paths must stay inside the archive. FIFOs, sockets, and devices are
rejected. Databases are inspected through disposable copies.

## Portable offline replay

The two replay selectors are mutually exclusive. A path given to `--replay` is
still treated as a session ID.

### Database session replay

```bash
ktx bench run --replay <session-id>
```

Reads a stream recorded with `ktx run --record-stream`, re-checks its hash, parser
count, usage, cost, and cache figures, and recompresses it with your current
`ktx.toml`. It makes no agent call, but opens the database like a write command.
`compression.pipeline_runs` lists up to 100 profile, route, and stage
combinations.

| Result                                              | Exit |
| --------------------------------------------------- | ---- |
| `PASS`, or `DRIFT` in usage, cost, or cache figures | 0    |
| `FAIL` on hash or parser mismatch                   | 6    |
| Selector, format, or configuration error            | 1    |
| No recorded stream                                  | 2    |
| Database or output failure                          | 4    |

### Fixture replay

```bash
ktx bench run --replay-file <path>
```

This is offline: no database, user configuration, plugins, network, containers, or
credentials. A version 1 fixture is one JSON object with no unknown fields:

| Section                | Content                                                                          |
| ---------------------- | -------------------------------------------------------------------------------- |
| `version`              | `1`                                                                              |
| `benchmark`            | `methodology_version`, `agent`, `model`, `task`, and a finite `score`            |
| `stream`               | `format` (`opencode-jsonl-1`), raw `content`, and its lowercase SHA-256          |
| `expected.parser`      | `tool_use_count`                                                                 |
| `expected.usage`       | `tokens_in`, `tokens_out`, `cost`, `cache_read`, `cache_write`; each may be null |
| `expected.compression` | Pipeline, baseline and compressed bytes, bytes saved, and ratio                  |

Null means not reported and differs from zero. The pipeline is always
`strip-ansi`, `dedup-blank`, `normalize`. Any mismatch exits 6 and stderr names the
failed checks. A malformed fixture exits 1 with
`failure_class=invalid-replay-fixture`.

### Export and refresh a fixture

```bash
KTX_DB="$KTX_OWNED_DB" ktx bench export --output /tmp/portable-replay-v1.json <session-id>
```

Set `KTX_OWNED_DB` to a database you own; the variable does not make it safe to
modify. Export reads it only. The session needs one benchmark row that agrees with
the stream, or export exits 1 with
`failure_class=invalid-replay-fixture-source`. Without `--output` the fixture goes
to stdout. The output may not alias the database.

To refresh the repository fixture:

1. Export to a temporary path and run `--replay-file` on it.
2. Review the whole stream for credentials, personal data, repository content,
   and local names or paths. Export does not redact.
3. Record the source and review in `internal/cli/testdata/README.md`.
4. Copy the file to `internal/cli/testdata/portable-replay-v1.json`. Do not edit
   expected values by hand.
5. Run `mage replayFixture` and `mage verify`.

## Non-goals

- Judging answers with a model.
- Significance, causal, or other inferential claims.
- Automatic removal of outliers.
