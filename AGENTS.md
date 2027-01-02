# ktx agent guide

ktx is a runtime-agnostic CLI that makes coding agents measurable and cheaper.
One Go binary, no library import, no daemon.

## Platform

Only Linux is supported. Retain non-Linux code and historical reports without
presenting them as qualified. Required Linux gates must pass; cross-compilation
cannot replace native execution. Terminal-mode `ktx run` needs readable procfs,
subreaper support, `pidfd_open`, and `waitid(P_PIDFD)` (normally Linux 5.4+),
and fails before spawning without them.

## Project documents

- [`ARCHITECTURE.md`](ARCHITECTURE.md) holds design intent and open questions.
  It is not a backlog or a settled blueprint.
- [`TODO.md`](TODO.md) is the backlog, edited by hand.

Do not implement an open question, or encode a guess about it in code, comments,
or prose. A new question goes in
[open discussions](ARCHITECTURE.md#open-discussions), with no preferred answer,
and gets one TODO item whose id it names. Resolve it by updating both files:
remove the question, close the item, and add only the work the choice selects.

## Working conventions

- **Boring before clever**: stdlib first, no ML dependencies, predictable
  behavior over maximal compression.
- **Cost is the contract**: evidence persisted to the database; numbers, not
  adjectives.
- **Reversibility before aggression**: originals recoverable before stronger
  compression.
- **Router wins, algorithm loses**: stable CLI; dispatch and measurement beat
  owning the best compressor.

Internal tracking IDs (decisions, milestones, plan tasks, acceptance criteria)
stay in AGENTS.md, ARCHITECTURE.md, and TODO.md, never in shipped files or
user-facing strings.

## Building

```bash
mage build           # build/ktx
mage check           # default target: build, tests, gates, vet, lint
mage install         # dev ktx on PATH, with this checkout's plugins
mage installRelease  # released ktx on PATH, with released plugins
```

Use `mage build` or `go build -o build/ktx ./cmd/ktx`. Never run a bare
`go build ./cmd/ktx`, which drops the binary in the repo root. More in
[development](docs/development.md).

## Database safety

[`docs/reference/database-safety.md`](docs/reference/database-safety.md) is the
canonical contract. In development, tests, CI reproduction, and rehearsal:

- never access the ambient live database;
- unset `KTX_DB` for each verification invocation;
- give each invocation a new disposable `HOME`, `XDG_DATA_HOME`,
  `XDG_CONFIG_HOME`, `XDG_CACHE_HOME`, and `XDG_STATE_HOME`; and
- rehearse migration only against an explicitly seeded temporary database.

Database-backed commands prepare a supported older schema by themselves.
`KTX_DB` selects a path but does not prove it disposable. Recover from a newer
database by moving the binary forward, never by lowering `user_version`.

## Schema releases

Schema releases also need a gate outside `mage check`. Prepare the disposable
3.2 GB fixture as in
[schema readiness](docs/reference/schema-readiness.md#schema-release-gate), then
run:

```bash
env -u KTX_DB \
  KTX_SCHEMA_RELEASE_WORK_ROOT="$root/work" \
  KTX_SCHEMA_RELEASE_REPORT="docs/evidence/schema-readiness/schema-readiness-release.json" \
  mage schemaReleaseGate
```

That report is passing authority only after a complete pass. The
`.attempt.failed.json` file beside it is the latest failed attempt, not
authority.

## Benchmarks

Follow the [benchmarking guide](docs/guides/benchmarking.md). Start with the
free preflight:

```bash
./build/ktx bench compare --preflight --spec prompt-cache-token-hit-rate --task crossfile-nav --format json
```

- Compare, rank, and `ktx optimize --live` call providers and can cost money.
  Do not run them unless asked.
- `bench list`, `show`, and `validate` only read archives. `summarize` rewrites
  the derived `summary.json`. None open your database or call a provider.
- Preflight makes no model call, but `--build` can use the network and change
  Docker's cache.
- Treat archives as sensitive, and historical evidence as static material.
- Rank and accept on cost by the
  [cohort cost rule](docs/guides/benchmarking.md#cohort-cost-selection). Unknown
  cost is never zero.
- Prompt-cache comparisons emit summary schema 5 under `cache-reuse-v2` and
  make no provider-internal claims.
