# TODO

The backlog for ktx, edited by hand. [`ARCHITECTURE.md`](ARCHITECTURE.md) owns
design intent and open questions.

## Architectural discussions

Each ends with a choice in [`docs/decisions.md`](docs/decisions.md); see
[AGENTS.md](AGENTS.md#project-documents).

- [ ] `rnyddtdowi` Instruction indexing and retrieval → [Question](ARCHITECTURE.md#instruction-indexing-and-retrieval)
- [ ] `nopgfefdwe` Trust, redaction, and audit → [Question](ARCHITECTURE.md#trust-redaction-and-audit)
- [ ] `askdmcbmqv` Layer 5 boundary → [Question](ARCHITECTURE.md#layer-5-boundary)
- [ ] `bzqxriruqd` Optimization readiness margin → [Question](ARCHITECTURE.md#optimization-readiness-margin)
- [ ] `fehjnqmrts` Optimization cost acceptance → [Question](ARCHITECTURE.md#optimization-cost-acceptance)
- [ ] `uwuhoalkjq` Routed-profile optimization → [Question](ARCHITECTURE.md#routed-profile-optimization)
- [ ] `vsbpexziab` Workload-informed optimization targeting → [Question](ARCHITECTURE.md#workload-informed-optimization-targeting)
  - Settle trust and redaction (`nopgfefdwe`) first.
- [ ] `guiiezgezj` Claude Code model telemetry → [Question](ARCHITECTURE.md#claude-code-model-telemetry)
- [ ] `gzwgisdpzn` Command surface pairs → [Question](ARCHITECTURE.md#command-surface-pairs)
  - Every command must be consistent in what it takes and prints, without needing to know how ktx works inside. Record any exception and why.
  - Follow the settled [output, ID, and exit code rules](docs/decisions.md#product-surface).
  - Today `ktx write` takes JSON while `ktx read` prints text, and `write` and `compress` print an ID as a JSON string.
  - `ktx read <id>` stays uncompressed but `ktx read <id> | head` does not, and the footer does not say so. Changing that revisits a firm decision.
- [ ] `wkqvhlzbnd` Hook time limit and commits → [Question](ARCHITECTURE.md#hook-time-limit-and-commits)
  - A compressing hook makes five commits with 16 disk syncs while it holds the write lock, so a slow disk delays every waiting hook.

## Work

- [ ] Warn when `head`, `keep-ends`, `truncate`, or `token-budget` runs before `json-block` (read-only diagnostics).
  - Warn only for valid built-in stages, not plugins that replace them. Keep the configured order, and do not run stages or reject the config.
  - Say that compacting first does not guarantee useful content survives.
  - Do not build a general stage-order checker.
- [ ] Allow verified `unwrap-result` text extraction while still protecting inner JSON.
  - Only for wrapper shapes that `unwrap-result` already recognizes. Unknown, ambiguous, malformed, and error wrappers stay as they are, and a plugin with the same name gets no permission.
  - Check the extracted text with the existing JSON rules, including NDJSON and JSON followed by text.
  - Keep the stage fallbacks and the final size check against the original input.
- [ ] Load local stage recipes and expand them in place within profiles.
  - Follow the [recipe decision](docs/decisions.md#compression). A recipe must act exactly like writing its stages in place, repeats and arguments included.
  - Resolve relative paths from the config's folder. Allow explicit absolute paths.
  - A missing or malformed recipe makes the whole config invalid. Unknown stages and bad arguments keep today's warnings.
  - Existing stage tokens and configs keep working.
- [ ] Inspect expanded recipe configuration.
  - Needs recipe loading, and uses the same resolver.
  - Show route order, profiles, flattened stages, recovery and timeout settings, where each stage came from, and built-in or plugin.
  - Never run stages or print plugin commands. Report a recipe that fails to load instead of a partial config.
- [ ] Keep recipe source and execution in benchmark snapshots.
  - Needs recipe loading. Do this before claiming recipe benchmarks are reproducible.
  - Read the config and recipes once, and keep both the sources and the expansion. Run only the frozen expansion.
  - Validation rejects sources and an expansion that disagree, and never reads the original files.
  - Archives without recipes validate as before.
- [ ] Record Claude Code tools beyond Bash, where output round-trips exactly, and failed calls without compressing them.
- [ ] Filter `ktx stats summary` to one session.
  - For the Claude Code band and pane, which should show the current session.
- [ ] Record recovery attempts for every hook runtime.
  - Today only OpenCode calls inside a collection window are recorded. Cover OpenCode, Claude Code, and Codex, inside and outside collection.
  - Link each attempt to its source by the exact footer command, and check the printed text byte for byte.
  - Change the schema only if the current record cannot hold attempts outside a collection window.
- [ ] Show recovery calls and bytes next to savings in `ktx stats`, per profile; needs the item above.
  - Keep existing totals. Show unknown coverage as unavailable, never zero.
- [ ] Make `TestHookDispatchRejectsSchemaUpgradeBeforeWriterOwnership` and `TestMigrationLockRetriesRemainAttemptBounded` independent of machine load.
  - At load 25 on 16 threads, the first hit its 2-second pipeline timeout and the second took 10.0 seconds against a limit of 8.61.
  - Wait on events, or time only the part under test. Do not change product time limits, and check that each test still fails when its behavior breaks.

## Only when triggered

- [ ] Rename physical compressed storage and change the artifact model only as explicitly selected and migrated work.
- [ ] Wrapper `step_finish` enrichment, only if a use case needs per-tool cost; never attach model-step fields to `tool_calls`.
- [ ] Structured parsers for a high-volume tool, only when a residual-delivery study shows one output shape dominates and existing stages cannot represent it.
  - A parser must keep failure blocks and exact occurrence counts.
- [ ] Replace Codex output directly, only when Codex supports `updatedMCPToolOutput`. Today ktx returns `decision: "block"`, so compressed output shows as hook feedback.
