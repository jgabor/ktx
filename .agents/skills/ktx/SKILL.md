---
name: ktx
description: >-
  Operate, configure, troubleshoot, analyze, benchmark, or develop
  github.com/jgabor/ktx, the coding-agent context measurement and compression
  CLI. Use for its OpenCode or Codex adapters, agent wrapper, pipelines,
  recovery, stats, live telemetry, SQLite database, benchmarks, or repository.
  Load before searching implementation source. Do not use for Android/Kotlin
  KTX libraries or Khronos KTX texture files.
---

# ktx

ktx is one Go binary with no daemon. It records coding-agent tool calls in
SQLite, can shrink tool output with deterministic pipelines, keeps the originals,
and reports measurements. Linux is the only supported operating system.

## Operating method

1. Classify the request: operator task on live data, read-only inspection,
   write-capable run (collection, compression, migration, paid benchmark), or
   repository development.
2. Pick the executable and data:
   - In a ktx checkout, run `mage build` and use `./build/ktx`. Otherwise use
     `ktx`.
   - `ktx db path` prints the resolved database; it honors `KTX_DB`.
   - Set `KTX_DB="$KTX_OWNED_DB"` only for a preconfirmed target. The `db`
     commands also accept `ktx db --path "$KTX_OWNED_DB" <subcommand>`.
3. Use `--format json` for automation, and `--format text` when you only read a
   `stats`, `stats breakdown`, `stats refetch`, `doctor`, `config show`, or
   `plugin list` result. Keep JSON for `stats summary`. Raw commands such as
   `read`, `write`, `compress`, and `decompress` take no format flag.
4. Exit `6` means a check ran and answered no; stderr says why. It is not a
   command error. See [exit codes](references/cli.md#exit-codes).
5. Keep evidence honest: unknown is not zero, and a missing artifact is not a
   failure.

## Common commands

```bash
go install github.com/jgabor/ktx/cmd/ktx@latest

ktx init opencode          # or: ktx init codex, ktx init claude
ktx init opencode --show

ktx run opencode run --format json "What is 2+2?"
ktx list --format text
ktx get <id> --format json

ktx stats --limit 10 --format text
ktx stats summary --window 72h --format json
ktx stats breakdown --window 72h --format json
ktx stats refetch --window 72h --format json

ktx telemetry list --session <session-id> --limit 1000 --format json
ktx doctor --format text
ktx db report --output -
ktx config show --format text
ktx plugin list --format text
ktx optimize --format text
```

- **Recovery:** run the `ktx read <source-id>` command from a footer on its own,
  exactly as printed. It prints the original text. Inside a pipe or command list
  the result is compressed again. `ktx get <id>` prints the JSON record.
- **Wrapper:** `ktx run` forwards child output with line normalization, so it is
  not byte-exact passthrough. See
  [wrapper collection](references/cli.md#wrapper-collection).
- **Optimize:** offline by default. `--live` calls a model and can cost money.
- **Tokens:** `prompt_cache_token_hit_rate_pct` is a token-weighted percentage of
  runtime-reported cache reads, not a provider request hit rate.

## Safety

- Development, tests, CI, and migration rehearsal must never use the ambient live
  database. Use a fresh disposable app root and unset `KTX_DB`.
- Query the live database only when the operator asks, with read-only commands.
- `KTX_DB` selects a path; it does not prove the path is disposable.
- Database commands prepare supported older schemas automatically. `ktx db
migrate` is only for diagnosis and disposable rehearsal.
- A database newer than the binary needs a newer binary. Never lower
  `user_version`.
- Replay fixtures and experiment directories can hold prompts, source, and
  secrets. Review a copy before sharing; do not rewrite retained evidence.

## References

Read only what the task needs:

- [CLI workflows](references/cli.md): commands, adapters, wrapper, paths, exits.
- [Pipelines](references/pipelines.md): stages, routing, outcomes, recovery,
  plugins, retries.
- [Database and telemetry](references/database-telemetry.md): database safety,
  schema, stats meaning, claim limits.
- [Benchmarks and development](references/benchmarks-development.md): compare,
  replay, cost selection, build, and test.

These are derived task summaries. Implementation and tests establish current
behavior; when a summary disagrees, check the source and fix the summary.

Full documentation is on GitHub:
[guides and reference](https://github.com/jgabor/ktx/tree/main/docs). In a ktx
checkout, read `AGENTS.md` first and follow its rules.

## Common mistakes

- Analyzing benchmark archives when the user asked for live `ktx stats`.
- Reading `prompt_cache_token_hit_rate_pct` as cache effectiveness or billing.
- Treating missing error state as success or missing cost as zero.
- Editing ktx's OpenCode plugin entries by hand. Re-run `ktx init opencode` after
  an upgrade, then restart OpenCode.
- Taking `ktx init ... --show` as proof that a runtime loaded the adapter.
