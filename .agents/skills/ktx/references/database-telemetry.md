# Database, stats, and telemetry

## Command classes

| Class            | Commands                                                                                                                       |
| ---------------- | ------------------------------------------------------------------------------------------------------------------------------ |
| No database      | Help, version, adapter, config, and plugin commands, `db path`, `prices`, replay-file, comparison preflight, corpus generation |
| Read-only        | `get`, `read`, `list`, `stats`, `decompress`, `bench report`, `telemetry list`                                                 |
| Inspect existing | `doctor`, `db report`, `bench export`                                                                                          |
| Write or migrate | `write`, `compress`, `hook`, `run`, `telemetry record`, `bench run` and database replay                                        |

Every database command prepares a supported older schema first; read-only
commands then open with SQLite `mode=ro` and `query_only`, and never create a
missing database. `ktx db migrate` is for diagnosis and disposable rehearsal. A
newer schema returns `schema-incompatible`: install a newer binary and never lower
`PRAGMA user_version`. `bench compare` and `rank` use their own isolated databases.

## Safe scope

- Development, tests, CI, and rehearsal never discover or open the ambient live
  database. `mage test`, `mage check`, and `mage verify` set up disposable HOME
  and XDG roots and unset `KTX_DB`; do the same by hand.
- Rehearse migration on a copy of a seeded database.
- Analyzing a user's live data is an operator task: read-only, aggregates, and no
  prompts, outputs, or identifiers in reports unless needed and safe.

## Tables

`sessions`, `tool_calls` (append-only originals), `compressed`, `bench_runs`,
`recorded_streams`, `session_telemetry` (model steps), and
`runtime_event_intervals` with `runtime_events` (benchmark collector).

## Stats

```bash
ktx stats --limit 20 --format json
ktx stats summary --window 72h --format json
ktx stats breakdown --window 72h --format json
ktx stats refetch --window 72h --format json
```

- Token figures are estimates. A call uses its first compressed artifact, or raw
  output. Calls Claude Code replaced with its own preview count as
  `calls.replaced_by_runtime` and are left out of token totals.
- `stats` skips groups under 2 calls or 50 delivered tokens.
- Summary schema 11 and breakdown schema 5 share window, calls, attribution, and
  latency. Only trusted ingress counts as identified; historical and unverified
  sessions are unknown. Empty `coverage_pct` is null.
- `prompt_cache_token_hit_rate_pct` is in percentage units from 0 to 100. A
  measured zero stays 0; other states have a null value. It is token-weighted over
  all accepted providers and models, not a provider request hit rate.
- Latency is measured, unknown, or malformed per call; only measured values form
  the distribution.
- Breakdown groups show delivery by tool, command, profile, route, disposition,
  and size band. `unobserved` means no retained disposition; do not guess why.
- `with_compressed_artifact` is coverage, not a success rate.
- `stats refetch` estimates cut text fetched again. It sees only recorded outputs
  (Bash only on Claude Code), so real net savings are probably lower.
  `not_checked` calls are unknown, never zero.
- Text output has no separate schema version.

Breakdown formulas:

```text
known_calls = successful_calls + error_calls
total_calls = known_calls + unknown_calls
error_rate_pct_of_known = error_calls / known_calls * 100
outcome_coverage_pct = known_calls / total_calls * 100
```

`ktx db report` emits JSON report schema 3 over every tool-call row, including
those without output, with the same formulas rounded to two decimals.

All fields:
[stats reference](https://github.com/jgabor/ktx/blob/main/docs/reference/stats.md).

## Model steps

The OpenCode plugin records model steps from OpenCode 2.5.1 and later stable 2.x.
Each numeric field is `measured` (including zero), `unknown`, or `malformed`. A
window total is measured only if every row measured it; values are never
reconstructed. `captured_at` is collection time, and ordinal is capture order.

Runtime `cost` is the runtime's reported figure, not a verified invoice. Keep it
separate from estimates priced from `prices.json`.

## Claim limits

Model-step evidence does not show provider requests, retries, cache hits, misses,
fills, eviction, or isolation, the billing meaning of a zero cost, or that
compression caused a change. Character-based output estimates and runtime tokens
are different evidence; do not add or subtract them.

## Live analysis

1. Run `ktx stats summary --window 72h --format json` first.
2. Reuse its `window.from` and `window.to` for any direct queries. The summary and
   later SQL are non-transactional views, so equality is not guaranteed and is not
   exact reproduction.
3. Report coverage before error, cost, latency, agent, or cache figures.
4. Say the database is live. Do not infer provider behavior or causally attribute
   movement to compression.

For direct SQL, open an explicit target read-only:

```bash
: "${KTX_READONLY_DB:?set a preconfirmed database target}"
sqlite3 -readonly "$KTX_READONLY_DB" "PRAGMA user_version;"
```

`-readonly` does not establish that you own the target. Do not use SQL to get
around schema checks or claim limits.
