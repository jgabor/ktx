# Changelog

## [Unreleased]

### Before you upgrade

- `ktx read` prints raw output. Use `ktx get` for JSON.
- Exit codes changed, and 6 means "the answer is no".
- `ktx prices` and `ktx db` need a subcommand.
- `--json` is gone. Use `--format json`.
- Run `ktx init opencode` again.
- Rebuild the `ktx-bench` image before `ktx optimize --live`.
- Upgrade every machine before using `command_regex`.

### Added

- `ktx stats refetch` estimates how much cut output agents fetched again and the net savings after that. The figures are estimates that are probably high; see [the method and its limits](docs/reference/stats.md).
- `[[route]]` rules accept `command_regex`, matched anywhere in the command. ktx v0.3.0 and older reject a config that contains it.

### Changed

- **Breaking:** `ktx read <tool-call-id>` prints the stored original output instead of the record as JSON. A session ID is now a usage error (exit 1); use `ktx get <id>` for JSON.
- **Breaking:** exit codes and arguments follow one rule on every command, so several `ktx bench` codes changed: bad options exit 1, unknown IDs 2, used IDs 3, and Docker, image, or auth failures 4. `ktx write` and `ktx hook` reject IDs that are not 16 lowercase letters, and `ktx prices`, `ktx config show`, `ktx bench compare`, and `ktx hook` reject extra arguments.
- **Breaking:** exit code 6 means a command finished and the answer is no, for example a failed `ktx doctor` or a blocked `ktx optimize`, with the reason on stderr. Treat other nonzero codes as errors; `ktx --help` lists them all.
- **Breaking:** a command group without a subcommand prints help on stderr and exits 1. Use `ktx prices update` and `ktx db path` instead of `ktx prices` and `ktx db`.
- **Breaking:** `ktx config show` and `ktx plugin list` no longer accept `--json`. Commands that print a raw value, stored bytes, or an ID now reject `--format`.
- **Breaking:** `ktx get`, `compress`, and `decompress` exit 1 instead of 2 when the ID exists but is the wrong kind, and the error names a command that takes it.
- **Breaking:** `--format text` prints text or is rejected, never JSON. Commands that print only a JSON document reject it.
- **Breaking:** benchmarks run on OpenCode 2, and archives from earlier releases no longer validate.
- `ktx bench compare` and `ktx bench rank` accept a login file from `opencode auth export` in `--auth`.
- Help and the bundled skill recommend `--format text` when an agent only needs to read a result.
- `ktx config show` reports each profile's timeout and recovery footer setting, including inherited ones.

### Removed

- **Breaking:** the read-description experiment is removed, with its `--read-description-treatment`, `--first-arm`, and `--estimated-cost-limit` flags and its `read-*` tasks.

### Fixed

- `ktx config show` prints each route's `subcommand`, and text output lists routes in match order.
- `ktx hook` no longer compresses a call that only runs `ktx read`, `get`, or `decompress` on an ID.
- `ktx optimize` and `ktx bench` replay and screening also treat those recovery calls as passthrough, so they no longer count savings `ktx hook` does not make.
- A failed benchmark preflight now says why. Reason codes, exit codes, and JSON output are unchanged.
- `ktx run` returns the command's own exit code when a signal stops it while ktx is still storing output, and no longer hangs on a stuck disk.
- `ktx optimize` prints the error behind a blocked or incomplete result on stderr.
- `ktx optimize --live` gets past preflight again. It now compares the `ktx-bench` image with the `ktx` you run, so older images are refused.
- ktx compiles for Windows. Only Linux is supported, and the Windows build is untested.
- `--help` anywhere in a command prints help and does nothing else.
- Help points to `ktx db path` instead of `ktx db --path`.
- `ktx stats`, `ktx list`, and `ktx db report` no longer block hooks on a large database. A command that cannot get a turn for 30 seconds fails instead of printing partial figures.
- Estimated API cost in benchmarks uses each model request's own price tier. It used the run's total input, which could double the estimate for models with a long-context price.
- `ktx stats` counts all text in an output that contains a NUL character, so figures for such outputs go up.
- Parallel hooks no longer fail with `database-unavailable` while another hook saves its call.
- Errors in `ktx.toml` no longer point at line 0.

## [0.3.0] - 2026-12-28

### Added

- ktx supports OpenCode 2, from 2.5.1 on. The `@jgabor/ktx` package compresses tool output, records model steps and shows the statistics sidebar there, and one entry in OpenCode's `plugins` list loads both parts. The shell tool, which OpenCode 2 renamed to `shell`, is still recorded as `bash`, so `tool = "bash"` routes keep working. OpenCode's own notices, such as `Exit code: 1`, reach the model unchanged. Failed calls and calls from inside Code Mode are left alone. The [OpenCode guide](docs/guides/opencode-telemetry.md) describes what is recorded.
- `ktx telemetry record` accepts `opencode_version`, and ktx stores it with each model step: 1.18.5, the default, or a stable 2.x from 2.5.1. Other versions are rejected. `ktx stats summary` pools steps from all of them in the prompt cache hit rate, because OpenCode 2 counts uncached input, cache reads and cache writes the same way.

### Changed

- **Breaking:** the `@jgabor/ktx` package no longer loads in OpenCode 1. Stay on `@jgabor/ktx@0.2.0` there (`opencode plugin -g -f @jgabor/ktx@0.2.0`); it keeps working with a newer `ktx`. `ktx init opencode` changes nothing on OpenCode 1 and says so, and `mage install` and `mage installRelease` skip it. The sidebar needs ktx v0.3.0 or newer.
- `ktx init opencode` installs through `opencode plugin add`. OpenCode 2 has no command for a project or a local folder, so with `--project`, and for the checkout folder `mage install` uses, ktx adds the entry to the `plugins` list itself, as OpenCode's documentation describes, and leaves every other byte alone. Install and `--uninstall` also remove the ktx entries an OpenCode 1 setup left in the old `plugin` list, in `tui.json`, and in `cli.json`, where OpenCode 2 copies them. A project entry now goes into the config file at the project root when neither the root nor `.opencode` has one.
- `ktx run opencode` starts OpenCode 2 sessions with `--standalone`, and says so on stderr, unless you pass `--standalone` or `--server`. OpenCode 2 would otherwise use its background service, whose ktx plugin would record and compress the same calls.
- With `ktx run --collection`, only the wrapper records OpenCode 2 model steps, so the two no longer report conflicting evidence.
- Benchmarks still run OpenCode 1.18.5 and load their own frozen copy of the plugin from `tools/bench/opencode-plugin`. Its content hash, and so the benchmark identity, is unchanged.

## [0.2.0] - 2026-12-26

### Added

- The OpenCode statistics sidebar moves into this repository's `@jgabor/ktx` OpenCode package as its `./tui` target, beside the `./server` target. It shows a sidebar panel with compression and prompt-cache figures for the last 15, 30 or 60 minutes (click the window to cycle) and delivered tokens per second beside the session prompt, through the `ktx` on `PATH`. When that ktx is a release older than v0.1.1, the panel shows one line saying to upgrade instead; development builds and pseudo-versions pass. The package claims OpenCode `>=1.18.5 <2` only. `mage opencodePackage` installs the package's locked dependencies with Bun and builds the TUI target, so `plugins/opencode` holds both targets for a folder install; `mage check` and CI run that build and the package's Node and Bun tests.
- Pushing a release tag `vX.Y.Z` now publishes the `@jgabor/ktx` OpenCode package to npm as version `X.Y.Z`, from the tagged commit, after `mage verify` passes. A tag-only publish job in the `npm-publish` GitHub environment publishes the tarball CI built and checked, through npm trusted publishing with a provenance attestation and no stored npm token; no other job gets an OIDC token. Every other CI run packs the package at a prerelease version and runs `npm publish --dry-run`. The new `mage opencodePackageContents`, also part of `mage check`, fails when npm would leave out the `./server` or `./tui` target, a file either imports, the README or the license. The package now ships a README and the MIT license and publishes with public access. The [release steps](docs/development.md#releasing) cover the one-time npm setup, the hand-published first version npm needs before it accepts a trusted publisher, and how to confirm the package and binary versions match.
- Codex gets a `ktx@ktx` plugin served from this repository's `.agents/plugins` marketplace: a `PostToolUse` hook that runs `ktx hook` and a `ktx:stats` skill that shows `ktx stats summary`, both through the `ktx` on `PATH`. `ktx init codex` now installs it with `codex plugin marketplace add jgabor/ktx` and `codex plugin add ktx@ktx` instead of merging a hook into Codex's `hooks.json`, prints those commands when `codex` isn't on `PATH`, and rejects `--project`. Install and `--uninstall` remove the hooks earlier ktx versions merged into `~/.codex/hooks.json` or `./.codex/hooks.json` and keep every other hook; install keeps them when `codex plugin list` does not show `ktx@ktx` afterwards. Every plugin check asks Codex only about the `ktx` marketplace, so a slow remote Codex marketplace cannot stall it. Trust the new hook once in Codex `/hooks`. `--show` reports the plugin, its marketplace and the `ktx` on `PATH`; `--uninstall` also removes the plugin and its marketplace. When Codex is set up for ktx, `mage install` points the Codex `ktx` marketplace at the checkout and `mage installRelease` at `jgabor/ktx`, and both refresh the installed copy; `mage installRelease` stops before installing anything when the latest release has no Codex plugin.
- Benchmark images now take the ktx binary and the `@jgabor/ktx` OpenCode package from the same build context and commit, and register only the package's `./server` target with `opencode plugin --global file:///opt/ktx/opencode-plugin` while the network is disabled, so nothing comes from the npm registry and `ktx init opencode` is no longer run in the image. `ktx bench compare --build` passes the checkout's commit and change state as build arguments, which the image stamps into the binary and writes beside the package, so image builds also work from a git worktree. `bench agent --capabilities` reports the binary's stamped commit, the package's commit and content hash, and every plugin OpenCode would load. Preflight requires exactly that one plugin, names `plugin_binary_commit_mismatch` when the package's commit differs from the binary's, and names `plugin_commit_mismatch` or `plugin_hash_mismatch` when the image's commit or package hash differs from the checkout under test. New archives use manifest schema 2, which records the commit and content hash and retains the package files under `opencode-plugin/`; validation recomputes the hash and requires the commit to match the repository commit. Methodology, attempt and summary versions are unchanged. The check that a generated plugin matches the binary is retired; manifest schema 1 archives keep validating as before, and `ktx bench validate` labels them `plugin_identity: historical_generated_plugin`.
- When OpenCode is set up for ktx, globally or in the current project, `mage install` builds the OpenCode package and points OpenCode at the checkout's `plugins/opencode` folder, and `mage installRelease` points it at `@jgabor/ktx` pinned to the installed release (`@jgabor/ktx@0.2.0` for v0.2.0). Both leave exactly one ktx entry in OpenCode's server and TUI plugin config: they remove only ktx's own entries, keep every other entry and comment, install through `opencode plugin`, and delete a `plugins/ktx.ts` that an earlier `ktx init opencode` generated. Neither runs `ktx init opencode` any more. `mage installRelease` stops before installing anything when the latest release has no OpenCode package or npm has no package for it. Without `opencode` on `PATH`, or with no ktx entry or generated plugin, OpenCode is left as it is.
- `mage install` now also points the `ktx` Claude Code marketplace at the local checkout and installs `ktx@ktx`, so Claude Code loads the plugin from your working tree. The new `mage installRelease` installs the latest ktx release with `go install` and points the marketplace at `jgabor/ktx` on GitHub. Each target replaces the other's marketplace, and both skip the plugin when `claude` is not on `PATH`.

### Changed

- Building from source now requires Go 1.26.12 or newer (was 1.26.10), which includes standard library security fixes in `net/http`.
- `ktx stats summary` emits schema 11 and `ktx stats breakdown` emits schema 5. Both report calls whose output the runtime replaced before the model saw it: `calls.replaced_by_runtime` in each, and `delivery_breakdown.replaced_by_runtime` with the size ktx received. These calls stay in the call total but not in token totals, and the `ktx stats` ranking leaves them out. The Claude Code and OpenCode statistics plugins accept summary schemas 10 and 11; a plugin from an earlier version rejects schema 11, so update it along with ktx.
- The database moves to schema 17, which adds a nullable `passthrough_reason` to `compression_dispositions`. Any database command upgrades schema 16 in one short step; existing rows keep an empty reason. `mage schemaReleaseGate` now measures upgrades from both schema 15 and schema 16.
- `ktx init opencode` now installs the `@jgabor/ktx` npm package through OpenCode's own `opencode plugin` command (`opencode plugin -g`, or in the current folder with `--project`) instead of writing a generated `ktx.ts`, so OpenCode gets compression, telemetry and the statistics sidebar from one package. The package is pinned to your ktx release (`@jgabor/ktx@0.2.0` for v0.2.0): re-run `ktx init opencode` after a ktx upgrade to replace the older pin; a re-run without an upgrade changes nothing. A ktx without a release number (`dev` or a pseudo-version) installs the unpinned package and says so, replacing a release pin; it keeps only a checkout folder entry, as `mage install` sets. If you used the separate `opencode-ktx` sidebar, remove its entry from `tui.json`, or OpenCode shows two ktx panels. ktx removes only its own entries from OpenCode's server and TUI plugin lists, keeping every other entry and comment, and install deletes a `plugins/ktx.ts` an earlier ktx generated, globally or in the project; a `ktx.ts` ktx did not generate stays. If `opencode plugin` fails, ktx puts every config file back as it was, so an earlier working entry keeps loading. Without `opencode` on `PATH`, install changes nothing and prints the commands; a scope that already has the right entry is reported as installed. `--show` reports ktx's entries, whether they match this ktx, and the `ktx` on `PATH`; `--uninstall` removes only ktx's entries; both exit 2 when there is nothing. If npm has no `@jgabor/ktx` for your release yet, as when v0.2.0 was tagged, use `mage install` from a checkout. `ktx init opencode` and the mage targets share one implementation, so they agree on the pin and on which entries are ktx's.

### Fixed

- Read commands such as `ktx list`, `ktx stats` and `ktx doctor`, and `ktx db migrate`, now recover after a ktx process was killed in the middle of a database write. They failed with `attempt to write a readonly database` until some other command wrote to the database. ktx now undoes the unfinished write first; committed data is unaffected.
- `ktx hook --runtime claude-code` no longer claims savings on Bash output that Claude Code replaces with its own preview. When output is too long, Claude Code saves it to a file and shows the model a preview whatever the hook returns; ktx now recognizes the `persistedOutputPath` field and records the call as passthrough, without an artifact. What the model read is unknown, so `ktx stats`, the band and the `/ktx` pane leave new calls like this out of raw and delivered tokens and the saved share. Rows recorded by earlier versions are unchanged, because the database can't show reliably which ones were affected, so stats that include them can overstate savings. The [Claude Code guide](docs/guides/claude-code.md#what-gets-compressed) describes the limits.

### Removed

- The ktx binary no longer carries a copy of the OpenCode plugin. The `@jgabor/ktx` package in `plugins/opencode` is the only plugin source: `ktx init opencode` installs it, benchmark images install it from the commit under test, and the tests and the Bun readiness gate run `plugins/opencode/server.ts` from the checkout. To update the plugin after a ktx upgrade, run `ktx init opencode` again; `ktx init opencode --uninstall` removes it. Benchmark archives that recorded a generated plugin still validate unchanged.

## [0.1.0] - 2026-10-22

### Added

- `ktx hook --runtime claude-code` accepts Claude Code 2.1.304 `PostToolUse` payloads: trusted calls get deterministic identity and explicit success (interrupted calls stay unknown), and compressed Bash `stdout` returns through `updatedToolOutput` with every other `tool_response` key unchanged. Background, image, interrupted, and non-string results pass through without running the pipeline.
- `ktx init claude` installs the `ktx@ktx` Claude Code plugin, published from this repository, through `claude plugin marketplace add jgabor/ktx` and `claude plugin install ktx@ktx`; without `claude` on `PATH` it prints those commands. The plugin holds a Bash `PostToolUse` hook and a mod that shows a band above the prompt and a `/ktx` pane of compression figures for all runtimes; the pane opens again in the next interactive session when it was left open. Both run the `ktx` on `PATH`, and the mod needs ktx v0.1.0 or newer. ktx never edits Claude Code settings files; `--show` reads `claude plugin list` and `--uninstall` removes the plugin and its marketplace. `mage claudePluginCheck` runs `claude plugin validate` and `claude plugin test` on the plugin.
- `ktx optimize` adds offline screening, explicit 24-launch controlled live qualification, outcome inspection, and conflict-checked preview/apply/rollback with private originals. Only `pipeline.default.stages` may change; generated-only results remain ineligible. Targets that apply cannot replace exactly (symlinked paths, extra hard links, other owners, special mode bits) block during screening, before paid qualification. Command-prefix, subcommand, and other-tool routes are admitted unchanged while no controlled or retained qualification call selects them; their profiles need only valid built-in stages.
- `ktx doctor` now reports informational database/WAL/SHM file sizes with observed, absent, and unavailable states, and points to `ktx db report` for record totals and logical payload bytes without running aggregates or cleanup.
- `ktx doctor` now reports static pipeline configuration validity, ordered route-to-profile mappings, stage warnings, and effective plugin overrides without executing stages or changing configuration; existing database-readiness behavior is preserved.
- Active benchmark inputs now use one explicit semantic registry, and new experiment manifests retain archive-relative byte snapshots and SHA-256 identities for source-independent validation and regeneration.
- A zero-call qualification freeze binds the recovery-aware midfile matrix, aggregate paid ceilings, runtime identities, pricing, and fail-closed preflight evidence before execution.
- Experiment summary generation, validation, ranking, and rendering share a structured Go contract for current archives.
- Current benchmark summaries retain cue-linked recovery outcomes and exact normalized tool-call repeat counts from isolated attempt databases without exposing call material.
- Recovery-aware comparisons use methodology v7 and summary schema 7 to rank quality-qualified configurations by complete runtime total tokens per correct task while retaining separate recovery, repeat, delivery, cost, quality, stream-call, and persisted-call authorities.
- `ktx bench screen` now evaluates explicit complete pipeline configurations over one frozen generated population without model or database access, emitting bounded aggregate reconciliation and a controlled-fact-gated shortlist.
- `mage schemaReleaseGate` now blocks schema releases unless the exact prior physical schema passes the retained 3.2 GB scale, generated-adapter concurrency, interruption/restart, correctness, and approved combined-workload limits. Memory is aggregate concurrent KTX RSS, with per-process peaks retained separately.
- The schema-readiness contract now requires automatic preparation for every supported stale database surface, single-owner timeout attribution, and reproducible controlled-host resource gates with a retained raw baseline and disposable fixture harness.
- Schema 14 adds explicit OpenCode collection evidence for hook-owned delivery, wrapper-owned runtime timing and lifecycle, acknowledged recovery cues, linked byte-exact recovery attempts, and the read-only `ktx stats live-validation` fixed-window report. Ordinary `ktx run` behavior remains unchanged.
- Schema 13 retains metadata-only `run` ingress collection scope and lifecycle closure evidence. Continuity qualification reports explicit gaps for missing closure, interruption, conflict, pre-deployment history, and unelapsed windows; after readiness, evaluation is read-only and does not migrate or backfill evidence.
- `ktx stats summary` schema 10 and `ktx stats breakdown` schema 4 report trusted-ingress agent-attribution coverage over the exact output-bearing call population; historical and unverified calls remain unknown, and empty coverage is null.
- New wrapper sessions record the launched executable as identified ownership; complete recognized OpenCode and Codex hooks can identify reused sessions, while compatibility input remains unknown and the first trusted identity wins.
- Schema 12 records session attribution authority separately from the existing agent label; historical labels remain readable and migrate as unknown.
- `ktx stats summary` schema 9 and `ktx stats breakdown` schema 3 report requested-window latency states, runtime provenance, measured coverage and time bounds, and millisecond distributions; unavailable latency remains null.
- Schema 10 preserves latency values while recording explicit measured, unknown, or malformed state, milliseconds, and runtime authority; migrated history remains non-authoritative.
- `view_image` uses an explicit empty passthrough profile by default, and the example configuration exposes the same route.
- Newly accepted source and artifact rows retain independent first-wins command provenance from the existing closed producer vocabulary. Schema 11 leaves historical provenance unknown and does not change content-only output.
- Optional `[logs]` configuration now makes one best-effort private typed JSONL append for database-unavailable diagnostics without changing stderr behavior.
- Current prompt-cache comparisons use methodology v6 and `cache-reuse-v2` to emit token-weighted summary schema 5; methodology v5, summary schemas 1–4, and `cache-reuse-v1` remain historical evidence.
- Schema-5 prompt-cache benchmark summaries now publish a fail-closed, quality-adjusted API-equivalent cost guard; valid rejected candidates remain evidence but are not recommended by rank.
- `ktx stats summary` schema 8 now token-weights `prompt_cache_token_hit_rate_pct` across all accepted providers and models under the supported runtime contract without changing the response shape. Measured zero remains zero, incomplete evidence remains null, and retained schema 6 summaries remain unchanged historical evidence.
- `mage engineeringVerify` retains component and real-process load reports plus a hash manifest. It requires load correctness, exact reconciliation, and supported-lock checks while keeping timing descriptive.
- Engineering verification now retains a separate blocked-decompression process report with output barriers, byte-exact output evidence, hook timing and outcome, participant classes, and exact storage reconciliation.
- Engineering reports now record first-class wall-clock timing, focused `ktx read` measurements, and a reproducible noise-aware comparison contract while preserving retained schema-1 evidence.
- Real-process load reports now compare matched writers-only and mixed-agent workloads with distinct sessions, exact reconciliation, supported failure rates, and actual and percentage contention penalties.
- A pinned developer hook-only contention workload uses the 4,096-byte seed-6001 fixture at concurrency 1/2/4/8/16/32. Its one warmup and five measured rounds per level produced 6 warmup and 30 measured labels, 378/378 completions, 36/36 reconciled rounds, zero observed failures, and exact totals of 378 sources, artifacts, dispositions, source producers, and artifact producers on disposable databases.

### Changed

- `ktx --version` reports the module version from Go build info, so a `go install github.com/jgabor/ktx/cmd/ktx@vX.Y.Z` build prints `vX.Y.Z` and an untagged build prints its pseudo-version. A build with no module version, such as `mage build`, prints `dev` instead of `0.1.0-dev`. A `-ldflags "-X …/internal/version.Version=…"` value still takes precedence.
- The generated OpenCode plugin now starts `ktx` through `node:child_process` and finds it with its own `PATH` search instead of `Bun.spawn` and `Bun.which`, so it runs under both Bun and Node. Its generated revision changes: run `ktx init opencode` (or `ktx init opencode --project`) again to refresh an installed copy (`mage install` refreshes discovered installs), and rebuild the benchmark image (a `ktx bench compare --preflight --build` run) so its plugin matches the binary.
- Development checks now run the generated OpenCode plugin tests on Node 22.18 or newer and keep a Bun generated-adapter gate. Mage resolves the real `node` and `bun` executables before it isolates `HOME` and passes them as `KTX_TEST_NODE` and `KTX_TEST_BUN`, so version-manager shims no longer break hermetic runs. CI installs Node 24 alongside Bun.
- Building from source now requires Go 1.26.10 or newer (was 1.26.5).
- Schema-readiness release evidence now lives in tracked `docs/evidence/schema-readiness/`; the release gate reads the historical failed report from there.
- Documentation is grouped into `docs/guides/`, `docs/reference/`, and `docs/reports/`; the former `benchs/` report moved to `docs/reports/`. `ktx init opencode` now points troubleshooting at `docs/guides/opencode-telemetry.md#troubleshooting`, `ktx bench export` help points at `docs/guides/pipelines.md`, and the read-description experiment reads its inputs from `docs/reports/normalization/`.
- The README now focuses on what ktx does, its results, and a quick start. Build, verification, and benchmark instructions moved to `docs/development.md`, and `docs/README.md` indexes every guide, contract, and report.

### Removed

- `ktx bench agent`, `ktx bench compare`/`rank`, and `ktx optimize --live` no longer reject `github-copilot/*` models; every `provider/name` model is accepted.

### Fixed

- Live-validation uses a provenance-free seven-case matrix at the existing path with a new exact pinned digest; previous matrix identities are no longer accepted.
- Normal benchmark capture now uses private stdout and stderr spools, aggregate-only usage interpretation, and verified recording publication; failed or over-limit last copies remain owner-recoverable without changing scoring or replay limits.
- Optional OpenCode telemetry now releases acknowledged persistence payloads while retaining exact evidence for duplicate suppression and conflict detection.
- Codex hook updates now coordinate shared-document mutations, publish complete replacements, detect observed external edits, and recognize relocated generated commands without deleting unrelated hooks or metadata.
- Newline-heavy compression avoids whole-input line arrays, empty pipelines skip JSON recognition, and route selection reuses lazily extracted command metadata without changing output or matching behavior.
- Exact-match experiments now use retained stream/database authority with methodology `v8-exact-match`, attempt schema 3, and summary schema 8. Retired experiment readers and the inactive cache probe are removed; tracked history remains unchanged without current-validation guarantees.
- Long-lived database writers now reject newer schemas before evidence mutation, and queries recheck schema compatibility after reopening from automatic readiness.
- Benchmark execution and validation now share captured pipeline configuration identities, and capability probes plus both comparison sides use the full immutable image ID resolved by preflight rather than a mutable tag.
- Owned command values no longer become help or format flags; namespace options support consistent placement, explicit false help and local format precedence. `ktx write` now reports acknowledgement delivery failure without rolling back committed evidence.
- `ktx run` now resolves wrapper flags once, honors explicit false values before and after the executable, and preserves literal child arguments after an explicit `--` boundary.
- `ktx bench run` now binds results to the completed wrapper's explicit session, never substitutes concurrent or historical sessions, and reports startup or interrupted collection failure without recording a false headline or replay.
- Experiment archive reads now reject traversal and escaping symlinks before access, and SQLite inspection uses private copies of confined database and WAL files without opening or migrating archive originals.
- Experiment summarization and validation now reject incomplete entry contracts and empty evidence, exclude damaged declared artifacts from target counts, and preserve inspection of incomplete archives.
- Active cache sequence, estimation, statistics, regeneration, and comparison code now has a separate package boundary from retired direct-provider probes.
- Recovery-aware validation now accepts target-met archives with unavailable auxiliary outcomes, and live comparisons can pin exact retained pricing bytes before any model attempt.
- Recovery-aware benchmark summaries now pair stream-derived source identities with persisted rows inside each attempt and expose separate counts, coverage, duplicate/retry observations, and bounded discrepancy reasons; unavailable authority remains null and stream-only failures are not converted into persisted outcomes. Schema-6 reports remain static history.
- Incomplete recovery-aware experiments now retain a structurally valid unavailable comparison and unmet-target reason; validation keeps historical partial summaries immutable and labels derived inspection separately.
- Required benchmark collection now retains delivered recovery cues and exact linked recovery attempts under the precreated interval owner; older archives without cue authority report recovery as unavailable.
- Recovery-aware comparison now leaves unavailable outcomes unranked, renders their state and reason, and validates generated schema-7 archives against methodology v7.
- `mage install` now refreshes already-enabled global and current-project OpenCode and Codex adapters after installing the development binary, preserves unrelated Codex hooks, and fails with an exact recovery command for every scope that does not refresh.
- Current user and agent guidance now consistently describes automatic stale-schema readiness, post-readiness read-only queries, forward-only newer-schema failure, isolated verification, and the separate production-scale schema release gate.
- Query, doctor, telemetry, hook, recovery, and retained-artifact inspection paths now prepare existing supported older databases automatically, then use read-only access where required. Missing-database, current-schema, newer-schema, coordination, and timeout contracts remain unchanged.
- Schema 15 preparation now uses an atomic primary-key cursor for bounded compressed-timestamp batches, populates sortable timestamps on every artifact write path, resumes after process termination, and publishes schema 16 without a data-sized final index build.
- Generated `ktx.ts` callbacks no longer kill KTX after 10 seconds; `ktx hook` retry preflight now uses writer-preferred coordination and stable `database-unavailable` attribution.
- `ktx run` now rejects an explicit empty `--record-stream=` value while preserving supported boolean and numeric forms and child arguments.
- Plugin commands now reject malformed configuration without mutation, and durable configuration, price-cache, report, experiment, preflight, and replay-fixture updates publish complete same-directory replacements without treating temporary files as authority.
- Current-schema hooks now fast-open without exclusive coordination, fall back to coordinated creation or migration, then revalidate schema under writer ownership and keep ordered source, artifact, and disposition commits inside one exclusive coordination window. A concurrent upgrade fails closed before hook evidence writes, while complete exact retries and pre-source rejections remain read-only.
- Database-unavailable diagnostics now identify the callback surface, pinned executable, database target, stable failure class, operation phase, elapsed wait, and observed Linux coordination blockers without exposing driver text or persisted content.
- Linux coordinator-timeout diagnostics now label verified supported blocker commands from a closed vocabulary and report all uncertain identities as `unknown`.
- Supported read-only database handles now coordinate with writers, and supported writers coordinate each SQLite transaction across processes.
- OpenCode ordinary telemetry and hook callbacks now share one arrival-order queue, and each write-capable database handle uses one process-local SQLite connection.
- SQLite lock exhaustion now returns `database-unavailable` with the canonical database path and retry guidance instead of driver lock diagnostics.
- `ktx read` now releases supported read ownership after retrieving a record, so blocked output no longer delays an unrelated supported writer.
- `ktx hook` now takes delivery footer policy from the selected retained artifact's recorded structured-recovery provenance. Exact retries preserve repaired JSON and NDJSON validity and ordinary retained-artifact footer behavior; legacy artifacts without provenance remain readable and keep conservative behavior without inferred reconstruction.
