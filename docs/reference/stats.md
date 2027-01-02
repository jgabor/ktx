# Stats and report fields

Every command here prepares a supported older schema if needed, then reads only.
See the [database safety contract](database-safety.md). JSON is the default;
`--format text` is shorter when you only need to read it.

| Command                     | Shows                                              | Schema |
| --------------------------- | -------------------------------------------------- | ------ |
| `ktx stats`                 | Tool and command groups ranked by delivered tokens |        |
| `ktx stats summary`         | Compact totals for a time window                   | 11     |
| `ktx stats breakdown`       | Delivery groups for the window                     | 5      |
| `ktx stats refetch`         | Savings left after agents fetched cut text again   | 1      |
| `ktx stats live-validation` | Gate report for one frozen collection window       | 1      |
| `ktx db report --output -`  | Evidence report over every stored call             | 3      |

Text output has no separate schema version. The current JSON contracts are
Summary schema 11, breakdown schema 5, and report schema 3.

## Shared rules

- Token figures are estimates: `ceil(characters / 4)` per call, then summed.
- A call uses its first compressed artifact (by timestamp, then smallest ID), or
  its raw output. Later recompressions are ignored.
- Windows are inclusive `[from, to]`, ending now. `--window` takes a positive Go
  duration and defaults to `30m`. Only calls with output and an RFC3339 timestamp
  count.
- Calls whose output Claude Code replaced with its own preview are counted as
  `calls.replaced_by_runtime` and left out of token figures.
- Unknown is not zero. Empty percentages are `null` in JSON and `-` in text.

## `ktx stats`

```bash
ktx stats --limit 20
```

Groups with fewer than 2 calls or fewer than 50 delivered tokens are left out, and
so are replaced calls. Command labels come from a fixed vocabulary; other commands
get an empty label so raw text is never shown.

## `ktx stats summary`

```bash
ktx stats summary --window 72h
```

Summary schema 11 is a closed object:

| Field                             | Meaning                                                                                             |
| --------------------------------- | --------------------------------------------------------------------------------------------------- |
| `window`                          | `seconds`, `from`, `to`                                                                             |
| `calls`                           | `total_with_output`, `with_compressed_artifact`, `replaced_by_runtime`                              |
| `tokens`                          | `raw_estimated`, `delivered_estimated`                                                              |
| `prompt_cache_token_hit_rate_pct` | `state`, `value`, `contributing_model_steps`                                                        |
| `agent_attribution`               | `authority` (`trusted_ingress`), `identified_calls`, `unknown_calls`, `total_calls`, `coverage_pct` |
| `latency`                         | State, counts, coverage, bounds, and distribution                                                   |

`prompt_cache_token_hit_rate_pct` is in percentage units from 0 to 100 when
`measured`, and a measured zero stays `0`. Otherwise `value` is `null`. It is
`sum(cache_read) / sum(uncached_input + cache_read + cache_write) * 100` over
OpenCode model steps in the window. It is token-weighted across all accepted
providers and models, including steps without a provider or model, and never
averages their percentages. Every counted step needs all three buckets. It is not
a provider request hit rate and says nothing about provider cache internals.

Agent attribution counts a call as identified only when trusted ingress
identified its session. `coverage_pct` is identified calls divided by all calls.

Each call's latency is `measured`, `unknown`, or `malformed`. Measured values have
`runtime` authority and milliseconds. `coverage_pct` is measured calls divided by
all calls. Bounds and `distribution_ms` (`count`, `min`, `p50`, `p95`, `max`,
`average`) use measured calls only; with none, the state is `unavailable` and they
are `null`.

## `ktx stats breakdown`

```bash
ktx stats breakdown --window 72h
```

Breakdown schema 5 has the summary's `window`, `calls`, `agent_attribution`, and
`latency`, plus:

| Field                | Meaning                                                                |
| -------------------- | ---------------------------------------------------------------------- |
| `generated_at`       | Report time                                                            |
| `outcomes`           | Success, error, and unknown calls, error rate, and coverage            |
| `tokens`             | Raw and delivered estimates, per-second rates, and `reduction_percent` |
| `delivery_breakdown` | Up to 100 groups, `other`, and `replaced_by_runtime`                   |

Outcomes use only the stored `is_error`: `false` is success, `true` is error, and
anything else is unknown. `exit_code` is diagnostic.

```text
known_calls = successful_calls + error_calls
total_calls = known_calls + unknown_calls
error_rate_pct_of_known = error_calls / known_calls * 100
outcome_coverage_pct = known_calls / total_calls * 100
reduction_percent = (raw_estimated - delivered_estimated) / raw_estimated * 100
```

An all-unknown population has a `null` error rate and coverage `0`. Groups have no
outcome rates. `with_compressed_artifact` is artifact coverage, not a success
rate.

Each group has `tool`, `command`, `subcommand`, `profile`, `route`,
`disposition`, `raw_output_size_band`, `calls`, `with_compressed_artifact`,
`raw_estimated`, and `delivered_estimated`. Groups are ranked by delivered
estimate. Groups, `other`, and `replaced_by_runtime` add up to the totals.

| Field                  | Values                                                                                   |
| ---------------------- | ---------------------------------------------------------------------------------------- |
| `command`              | `cat`, `find`, `git`, `grep`, `ls`, `rg`, or `null`                                      |
| `subcommand`           | `diff`, `log`, or `status` for `git`, else `null`                                        |
| `route`                | `matched`, `default_fallback`, or `null`                                                 |
| `disposition`          | `artifact_persisted`, `intentional_passthrough`, `anti_worsening_rejected`, `unobserved` |
| `raw_output_size_band` | `empty`, `1-1k`, `1k-10k`, `10k-100k`, `100k+` (characters, in binary thousands)         |

`intentional_passthrough` covers configured passthrough, direct recovery calls,
and safe raw delivery. `anti_worsening_rejected` means the pipeline or footer
would not have made output smaller. `unobserved` means no retained disposition,
as with historical or collection-only calls. A disposition only moves forward, to
`artifact_persisted`; it is not a log of retries.

## `ktx stats refetch`

```bash
ktx stats refetch --window 24h
```

`ktx stats summary` counts every cut token as saved, but agents often read the
missing lines again with `sed`, `cat`, or another command. For each compressed
call, refetch looks for the cut lines in the next 15 recorded outputs of the same
session, as the agent received them.

- Lines are compared whole, ignoring ANSI codes, surrounding whitespace, and one
  leading line number. Lines under 20 characters are ignored.
- Text both cut and delivered by one call counts as neither.
- Each later line counts once, against the most recent call missing it.

| Field                          | Meaning                                                           |
| ------------------------------ | ----------------------------------------------------------------- |
| `gross_saved_estimated`        | Raw minus delivered tokens; equals the breakdown difference       |
| `checked`                      | Calls with at least one known later output                        |
| `refetched_estimated`          | Size of later lines that returned cut text                        |
| `net_estimated`                | Checked gross savings minus refetched; can be negative            |
| `omitted_lines`                | Cut lines, and how many came back                                 |
| `baseline_lines`               | Delivered lines that came back anyway                             |
| `net_after_baseline_estimated` | Net without charging repeats up to the baseline share             |
| `lookahead`                    | Calls with all 15 later outputs, and output coverage              |
| `not_checked`                  | `no_later_output`, `rewritten`, or `short_lines_only`; never zero |

`totals` holds these, and `by_profile` and `by_command` repeat them for up to 100
groups each plus `other`. `net_after_baseline_estimated` does not add up across
groups. The report also has `window`, `calls`, `method`, and `limits`.

Read the figures with these limits. Real net savings are probably lower:

- Only recorded outputs are searched. On Claude Code that is Bash only, so the
  Read tool is missed.
- Extra model turns for fetching are not counted.
- A session is one agent process; subagents in it share the searched outputs.
- Fetching a whole output again raises the baseline.
- Use a window of a day or more, or many calls have an incomplete lookahead.

The report costs much more than the summary, so do not poll it. It reads in short
turns so hooks are not blocked.

## `ktx stats live-validation`

```bash
ktx stats live-validation --from <UTC> --to <UTC> --collection <id> --ingress run --candidate keep-ends:73:1
```

A gate report for one explicit collection, created with `ktx run
--collection=<id>`. The window is half-open `[from, to)` and must be exactly
259,200 seconds to qualify. Ingress `run` and candidate `keep-ends:73:1` are the
only accepted values. Each gate reports `qualified` or `blocked`, covering
delivery, disposition, outcomes, recovery, run closure, latency, and continuity.
`--matrix` and `--receipt` override the locations of the pinned evidence files;
different bytes block qualification. A blocked report is printed in full and exits
6, with the reason on stderr.

## `ktx db report`

```bash
ktx db report --output -
```

Report schema 3 covers every row in `tool_calls`, including calls without output
or a valid timestamp. `failure_metrics` uses the outcome rules and formulas above,
rounded to two decimals. Its `exit_codes` is a diagnostic distribution only. The
report is JSON only, has no time window, and sees the database as it was when it
started, while hooks keep writing. `--output` may not point at the source
database.
