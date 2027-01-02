# TODO

The backlog for ktx, edited by hand. [`ARCHITECTURE.md`](ARCHITECTURE.md) owns
design intent and open questions.

## Architectural discussions

Each records a choice; see [AGENTS.md](AGENTS.md#project-documents).

- [ ] `rnyddtdowi` Instruction indexing and retrieval → [Question](ARCHITECTURE.md#instruction-indexing-and-retrieval)
- [ ] `nopgfefdwe` Trust, redaction, and audit → [Question](ARCHITECTURE.md#trust-redaction-and-audit)
- [ ] `askdmcbmqv` Layer 5 boundary → [Question](ARCHITECTURE.md#layer-5-boundary)
- [ ] `bzqxriruqd` Optimization readiness margin → [Question](ARCHITECTURE.md#optimization-readiness-margin)
- [ ] `fehjnqmrts` Optimization cost acceptance → [Question](ARCHITECTURE.md#optimization-cost-acceptance)
- [ ] `uwuhoalkjq` Routed-profile optimization → [Question](ARCHITECTURE.md#routed-profile-optimization)
- [ ] `vsbpexziab` Workload-informed optimization targeting → [Question](ARCHITECTURE.md#workload-informed-optimization-targeting)
- [ ] `guiiezgezj` Claude Code model telemetry → [Question](ARCHITECTURE.md#claude-code-model-telemetry)
- [ ] `gzwgisdpzn` Command surface pairs → [Question](ARCHITECTURE.md#command-surface-pairs)
- [ ] `wkqvhlzbnd` Hook time limit and commits → [Question](ARCHITECTURE.md#hook-time-limit-and-commits)

## Work

- [ ] Warn when `head`, `keep-ends`, `truncate`, or `token-budget` runs before `json-block` (read-only diagnostics).
- [ ] Allow verified `unwrap-result` text extraction while still protecting inner JSON.
- [ ] Load local stage recipes and expand them in place within profiles.
- [ ] Inspect expanded recipe configuration.
- [ ] Keep recipe source and execution in benchmark snapshots.
- [ ] Record Claude Code tools beyond Bash, where output round-trips exactly, and failed calls without compressing them.
- [ ] Filter `ktx stats summary` to one session.
- [ ] Record recovery attempts for every hook runtime.
- [ ] Show recovery calls and bytes next to savings in `ktx stats`, per profile; needs the item above.
- [ ] Make `TestHookDispatchRejectsSchemaUpgradeBeforeWriterOwnership` and `TestMigrationLockRetriesRemainAttemptBounded` independent of machine load.

## Only when triggered

- [ ] Rename physical compressed storage and change the artifact model only as explicitly selected and migrated work.
- [ ] Wrapper `step_finish` enrichment, only if a use case needs per-tool cost; never attach model-step fields to `tool_calls`.
- [ ] Structured parsers for a high-volume tool, only when a residual-delivery study shows one output shape dominates and existing stages cannot represent it.
