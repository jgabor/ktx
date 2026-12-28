# ktx Architecture

Conceptual architecture for ktx. This document describes **what the system is for**, **how its parts relate**, and the unresolved architectural questions. It is not an executable work backlog. Actionable work and discussion tasks live in [`TODO.md`](TODO.md).

For product direction, see `.agentera/vision.yaml`. For recorded choices already made in discussion, see `.agentera/decisions.yaml`. For agent workflow and document maintenance, see `AGENTS.md`.

---

## Purpose

ktx is a single, runtime-agnostic command-line layer that coding agents can adopt without importing a library or running a background service. It exists to make agent work **measurable** and **cheaper**: every meaningful interaction leaves evidence, and compression reduces what reaches the model without hiding the cost of doing so.

The architecture serves two audiences at once:

- **The agent runtime** — transparent interception, minimal friction, predictable behavior.
- **The agent-native developer** — inspectable records, reversible compression, and a benchmark number that can be cited and disputed.

Compression is the demonstrator. Measurement is the contract. The benchmark is the headline.

---

## Architectural goals

| Goal                                  | Meaning                                                                                                            |
| ------------------------------------- | ------------------------------------------------------------------------------------------------------------------ |
| **Invisible until needed**            | Normal agent workflows proceed unchanged; value appears in summaries, queries, and benchmarks—not in ceremony.     |
| **Evidence over claims**              | Savings and cost are derived from stored observations, not from marketing or one-off demos.                        |
| **Reversibility before aggression**   | Compression may be strong only where originals can be recovered on demand.                                         |
| **Stable surface, evolving dispatch** | The user-facing CLI stays boring and stable; what happens behind the router can improve without breaking adoption. |
| **One artifact**                      | A single binary the runtime invokes—no daemon requirement, no library coupling.                                    |

---

## Conceptual system

At the highest level, ktx is a loop:

```text
observe → classify → transform → measure → persist → report
```

Every adoption path feeds this same loop. An observation (one tool call and its output) enters at the top; evidence comes out at the bottom:

```mermaid
flowchart TD
  subgraph ingress["Ingress — how observations reach ktx"]
    W["Wrapper<br/>ktx run wraps the<br/>agent process"]
    S["Sidecar<br/>a running agent sends<br/>events to ktx write"]
    H["Hook<br/>runtime adapter calls ktx hook<br/>on each tool call"]
  end

  O["Observe<br/>normalize the event into one flat tool_call record"]
  C["Classify<br/>router picks a pipeline profile"]
  T["Transform<br/>run the profile's stages in order"]
  G{"Pipeline anti-worsening gate<br/>is the result smaller<br/>than the input?"}
  F{"Optional recovery cue<br/>is result + cue still<br/>smaller than input?"}
  M["Measure<br/>tokens, cost, content hash"]
  P["Persist<br/>original always kept; compressed row<br/>added only when a transform helped"]
  R["Report<br/>ktx get / list / bench / decompress"]

  DB[("SQLite database — ktx.db<br/>sessions, tool_calls, compressed,<br/>bench_runs, recorded_streams")]
  PR["prices.json<br/>model price cache<br/>(a file, not a table)"]

  W --> O
  S --> O
  H --> O
  O --> C
  C --> T
  T --> G
  G -- "yes: keep result" --> F
  G -- "no: discard result,<br/>keep original input" --> M
  F -- "disabled or yes: deliver result;<br/>persist content only" --> M
  F -- "no: discard result,<br/>keep original input" --> M
  M --> P
  P --> R
  P --> DB
  R --> DB
  M -.-> PR

  classDef gate fill:#374151,color:#f9fafb,stroke:#4b5563
  classDef store fill:#111827,color:#f9fafb,stroke:#374151
  class G,F gate
  class DB,PR store
```

Two steps in the loop have internal structure worth seeing on their own. Classify and transform work like this:

```mermaid
flowchart LR
  subgraph layers["Five layers — conceptual context-waste categories<br/>(not router inputs or code modules)"]
    L1["L1 Shell — command stdout and stderr"]
    L2["L2 Tool — large tool and MCP payloads"]
    L3["L3 Code — file reads, diffs, dumps"]
    L4["L4 Instructions — rules, skills, agent docs"]
    L5["L5 Memory — history, cross-session carry"]
  end

  RM["Supported route metadata<br/>tool name, command prefix,<br/>command regex, subcommand,<br/>exit status"]
  C["Router<br/>evaluates ordered rules;<br/>first match or default"]

  subgraph profiles["Profiles — named stage lists in ktx.toml"]
    P0["pipeline.default<br/>passthrough when no ktx.toml exists"]
    PX["pipeline.&lt;name&gt;<br/>configured named profile"]
  end

  subgraph stages["Stages — bytes in, bytes out, error or nil"]
    B["Built-in Go stages<br/>unwrap-result, strip-ansi, dedup-blank,<br/>normalize, head, truncate, keep-ends,<br/>grep, grep-v, token-budget, replace"]
    U["User plugins — ktx.toml plugin blocks<br/>subprocess: stdin in, stdout out<br/>same name shadows a built-in<br/>(last writer wins)"]
  end

  RM --> C
  C --> profiles
  profiles --> stages
```

### Grammar

The diagrams above use five nouns that build on each other. In order from outermost to innermost:

| Term        | What it is                                                                                                                                                                                                                                                                                                                                                                       | Examples                                                                                                                                                          | Where it lives                                                                               |
| ----------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------- |
| **Ingress** | An adoption mode: how ktx receives observations from an agent. Ingress variants converge on the same internal loop; the choice only changes _where_ observation begins.                                                                                                                                                                                                          | Wrapper (`ktx run`), Sidecar (`ktx write`), Hooks (`ktx init <runtime>` adapters delegating to `ktx hook`)                                                        | Agent runtime + ktx CLI                                                                      |
| **Layer**   | A category of agent context where waste appears. Layers describe problem domains, not router inputs, profile names, or separate code modules.                                                                                                                                                                                                                                    | L1 Shell (command output), L2 Tool (MCP payloads), L3 Code (file reads, diffs), L4 Instructions (rules, skills), L5 Session+memory (history, cross-session carry) | Conceptual taxonomy only; no layer field exists in the record today                          |
| **Profile** | A named, ordered list of stage tokens that the runner executes. Profiles are selected by ordered configured routes over tool name, command prefix, command regex, subcommand, and exit status; the first matching route wins and otherwise `default` runs. Content shape and conceptual layers do not select or imply profiles.                                                  | `[pipeline.default] stages = ["strip-ansi", "head:100"]`                                                                                                          | `ktx.toml` `[pipeline.<name>].stages`; inspectable via `ktx config show --json`              |
| **Stage**   | A single bytes-in → bytes-out → error-or-nil transform. Stages are the atoms a profile is built from. The runner enforces the conservative-on-failure contract around every stage; stage authors cannot violate it. Built-in Go stages and external subprocess stages share the same `Stage` interface.                                                                          | `strip-ansi` (no arg), `head:100` (arg = line count), `token-budget:2000`, `grep:^error:`                                                                         | Go package `internal/pipeline/stages`; also any command addressable via a `[[plugin]]` block |
| **Plugin**  | A user-registered external stage: a shell command ktx spawns with input on stdin and output on stdout. Plugins are registered after built-ins, so a plugin named `head` shadows the built-in `head` (last-writer-wins); removing the block restores the built-in. A plugin is just another stage from the runner's perspective — the only difference is _how it got registered_. | `[[plugin]] name="myf", command="/usr/local/bin/myf", description="custom filter"`                                                                                | `ktx.toml` `[[plugin]]` blocks; managed via `ktx plugin add/list/remove`                     |

**How they relate:** An **ingress** path delivers a tool_call to ktx. The router evaluates configured metadata rules and picks a **profile**. The conceptual **layer** taxonomy describes where context waste occurs but does not drive that selection. The profile is an ordered list of **stage** tokens; each stage (built-in or **plugin**) transforms bytes. The pipeline result passes the anti-worsening gate, then is measured and persisted. None of these nouns know about each other's internals — ingress is layer-agnostic, layers are not a code module, profiles name stages by token, and plugins are just stages registered from ktx.toml.

**Observe** — Capture what the agent (or its tools) produced: command output, tool payloads, file reads, static instructions, session history.

**Classify** — Select a configured profile from supported tool-call metadata, preserving the default when no route matches. The router wins; individual algorithms are interchangeable behind it.

**Transform** — Apply compression through built-in behavior, user configuration, or both. Whether memory-oriented distillation belongs in this loop is not yet specified; see [Layer 5 boundary](#layer-5-boundary). Failure is conservative: a stage that errors, produces empty output from non-empty input, or is unknown passes its input through unchanged. After all stages run, the anti-worsening gate discards the whole result unless it is smaller than the input. A lossy hook profile may then add a configured recovery cue; a second gate suppresses the transform unless the result and cue together remain smaller than the original.

**Measure** — Attach quantitative evidence: tokens in, tokens out, cost, integrity fingerprints. Numbers, not adjectives.

**Persist** — Write per-interaction and per-session evidence; records are queryable later via the database. Originals are append-only and never deleted; compressed artifacts are separate rows that point back to their source by id.

**Report** — Surface run summaries, inspection queries, and aggregated benchmark results—including the headline number that proves savings.

The loop is the system; adoption mode only changes _where_ observation begins.

Default database file: `$XDG_DATA_HOME/ktx/ktx.db`. Normal commands select an alternate database through `KTX_DB`. Within the `ktx db` namespace, the per-invocation `--path <file>` flag takes precedence over `KTX_DB` (Decision 8 revised).

---

## Integration topology

Agents differ in how they can host external tooling. ktx accommodates multiple adoption paths that converge on the same internal loop and the same database:

| Mode        | Role                                                                                                                                                                              |
| ----------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| **Wrapper** | ktx launches or wraps the agent process; observation starts at invocation. Suited to non-interactive and pipe-friendly workflows. Agent output to the caller remains transparent. |
| **Sidecar** | An already-running agent sends events to ktx; observation starts when data arrives. Suited to richer runtimes and custom integrations.                                            |
| **Hooks**   | ktx is wired into the agent's configuration; observation runs silently inside long-lived sessions (including TUIs). Suited where wrapping the process is impractical.             |

Tool-call records use KTX-owned persisted identifiers. Runtime identifiers are
correlation inputs, not database identities. Deterministic identity is eligible
only when a recognized, trusted native ingress verifies a complete usable
runtime/session/call tuple. The OpenCode hook and wrapper, the Codex
PostToolUse hook, and the Claude Code PostToolUse hook
(`ktx hook --runtime claude-code`) meet that provenance boundary;
caller-supplied runtime text in generic sidecar or flat input does not. Eligible tuples derive the same source
ID across process, machine, hook, and wrapper boundaries. Missing, malformed,
or unverified tuples receive a fresh NanoID with no deduplication guarantee.
That fallback applies when a payload selects a recognized adapter path, such as
OpenCode, but lacks its complete native tuple; a caller ID cannot substitute for
the tuple. Legacy flat ingress without a recognized runtime-adapter
discriminator remains compatible by preserving a caller-supplied ID, or
generating a fresh ID when none is supplied.

Native correlation is separate from KTX session ownership: the first accepted
delivery owns the source row's KTX session association, and an exact retry
through another KTX session does not move it or increment another roll-up.
Exact eligible retries compare runtime, tool, canonical input evidence, and
output bytes. Equal evidence converges on one source row; later metadata does
not enrich it. The first compressed artifact is authoritative once persisted,
and pipeline changes cannot replace it. A concurrent exact retry may receive
source output if it checks before any artifact exists; retries after persistence
return the first artifact. Changed authoritative evidence is a conflict and
leaves the first evidence unchanged. Historical random-ID rows and new
deterministic rows coexist without migration, aliases, or reconstructed runtime
identifiers.

Architecturally, these are **ingress variants**, not separate products. Inspection, compression, reversibility, and benchmarking must not depend on which path recorded the data.

---

## The five compression layers

Context waste appears at different stages of an agent session. ktx aims to address all of them through one dispatch model—not five separate tools.

| Layer                | What it targets                                      | Architectural intent                                                                                                  |
| -------------------- | ---------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------- |
| **1 — Shell**        | Command-line stdout and stderr                       | Filter noise before tool results enter context. Highest volume, lowest semantic risk when done conservatively.        |
| **2 — Tool**         | Large structured tool and MCP payloads               | Compact or sandbox bulky results; retrieve detail only when the agent asks.                                           |
| **3 — Code**         | File reads, diffs, exploration dumps                 | Prefer outlines and targeted excerpts over full-file dumps.                                                           |
| **4 — Instructions** | Always-on project memory (rules, skills, agent docs) | Shrink static context loaded every session without dropping safety-critical constraints.                              |
| **5 — Memory**       | Conversation history and cross-session carry         | Its boundary, lifecycle, and distillation mechanism are not yet specified; see [Layer 5 boundary](#layer-5-boundary). |

Layers organize the problem space rather than defining separate binaries, long-running services, or automatic **pipeline profile** mappings. Operators map supported tool-call metadata to named profiles through ordered route configuration; unmatched calls use the default profile.

Layer 5 names the cross-turn and cross-session context problem. Whether and how ktx addresses it is not yet specified; see [Layer 5 boundary](#layer-5-boundary).

---

## Core components (conceptual)

These are logical roles, not implementation modules. Names may change as discussion proceeds.

### Ingress

Accepts observations from wrapper, sidecar, or hook paths. Normalizes them into a common internal representation before classification.

### Router

Evaluates ordered route rules over tool-call metadata and selects a pipeline profile; output content does not affect the choice. This is the intentional center of gravity: ktx optimizes for **correct dispatch**, not for owning the best compression algorithm in every category.

### Pipeline

Executes an ordered sequence of transformation stages—built-in, configured, or external—producing compressed output and failure semantics when a stage cannot run safely.

Planned recipe composition adds reusable, stage-only lists within profiles. Explicit local recipe references expand in place before execution; routes and profile settings remain in the main configuration. The runner still sees one linear stage sequence, not nested pipelines or universal preprocessing. Recipe loading (`uqzkhxblqv`), expanded inspection (`xcgrunrboy`), and benchmark snapshots (`wfotebznsl`) remain open implementation and verification work in `TODO.md`, not shipped behavior.

### Reversibility

Retains originals keyed for retrieval on demand. Lossy hook profiles may append an agent-visible recovery cue containing the canonical source ID and `ktx read <source-id>`, which returns the raw output. Recovery cues are configuration-controlled and emitted only when the compressed result plus the cue remains smaller than the original. Direct recovery commands are never compressed. The persisted compressed artifact remains content-only.

### Persistence

Writes session-scoped and call-scoped records to the database: inputs, outputs, metrics, and references into the reversibility layer. Exposed as mechanical I/O (`read` / `write`) and higher-level query (`get` / `list`).

Database schema readiness is internal to every database-backed surface. Missing
state keeps the surface-specific creation or logical-empty behavior, every
supported older schema is prepared automatically, and a schema newer than the
binary fails before writes. Query and inspection operations remain read-only
after readiness. KTX alone owns startup, contention, operation, and migration
deadlines; adapters do not add a competing callback timeout.

### Measurement

Ingests telemetry only from the agent runtime without rewriting it. Provider and model identity may be emitted by the runtime or inferred from explicit runtime configuration, with provenance. Reported cost, including literal zero, remains runtime evidence. Provider documentation and pricing catalogs remain semantic/reference/estimate sources, not telemetry. A separate nullable API-equivalent estimate is reconstructed from cache-aware models.dev prices for uncached input, cache reads, cache writes, output, and reasoning. Benchmark experiments retain the exact resolved pricing record so estimates can be regenerated without consulting mutable live data. Historical direct-provider fixtures may remain for offline compatibility and provenance, clearly labeled unsupported for current collection. Aggregate runtime tokens, labels, configured identity, and historical fixtures never establish provider-internal cache hits, misses, fills, eviction, request boundaries, isolation, or prefix composition.

### Benchmark

Aggregates persisted evidence into comparable headline metrics—reported cost per correct answer, estimated API cost per correct answer, savings over baseline, and related reports—using a published methodology. New evidence summaries use deterministic descriptive distributions, pair baseline and candidate attempts by execution cycle, and annotate rather than remove outliers; they do not make inferential significance claims. Cache-aware comparisons retain cold observation and warm-up evidence separately from measured-warm headline attempts. Comparisons vary runtime, model, and provider configurations while collecting only runtime observations and identity provenance; they remain observed-only and make no provider-internal hit, miss, fill, request-boundary, isolation, or prefix-composition claim. Rebuild penalties and cumulative break-even use the retained API-cost estimates.

The Go experiment module owns KTX-native task and scoring contracts, retained manifests and attempts, pricing snapshots, deterministic summaries, comparison, validation, and ranking. This native evidence supports the cost-without-quality-loss contract. KTX does not own a general-purpose agent-evaluation harness.

Optional release validation may use an externally pinned evaluator. That evaluator owns agent execution, authentication, Python and environment setup, and its package and dependency lifecycle. The completed BenchFlow/SkillsBench campaign remains historical external evidence, not permanent KTX product scope; its original model, authentication, rollout files, and provenance remain intact. Each explicit retained KTX database remains native product evidence and is opened read-only for audit. SQLite remains product evidence; external assignment, cache-control, and orchestration metadata remain file artifacts outside the database.

### Extension registry

A discoverable set of user-supplied behaviors that pipelines can invoke. Distinct from hook installation (which wires ktx into an agent runtime) and from persistence (which holds evidence).

---

## I/O and query separation

Architecturally, ktx distinguishes **mechanical I/O** from **derived inspection**:

- **I/O** (`read`, `write`, `decompress`) moves stored data faithfully, with no output-format flag. `read` and `decompress` return raw output bytes verbatim; `write` accepts a raw JSON record.
- **Query** (`get`, `list`, `db report`, `bench`) aggregates, filters, and formats for humans or downstream tools. JSON by default; `--format text` for humans.

Compression produces new records from existing ones; decompression recovers prior bytes through the public surface. Benchmark reads from the same evidence as inspection: no parallel truth.

---

## Quality attributes

| Attribute                | Target behavior                                                                                                                                                       |
| ------------------------ | --------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| **Transparency**         | Wrapped agents behave like unwrapped agents from the caller's perspective; side effects of measurement stay out of the agent's primary I/O where silence is required. |
| **Conservative failure** | When compression cannot run safely, pass through unchanged and record that fact—never substitute guessed content.                                                     |
| **Empirical default**    | Machine-readable output is the default; human-readable views are opt-in. Exit codes encode outcome class.                                                             |
| **Local-first**          | Evidence and reversibility material remain under the developer's control on disk; no required cloud account for core operation.                                       |
| **Boring extension**     | Prefer universal, inspectable extension mechanisms over embedded domain-specific languages or opaque magic.                                                           |

---

## Resolved tension (intentional)

ktx will not win every compression benchmark against specialized tools. It wins by **dispatching** the right strategy per layer, **recording** what happened, and **proving** savings and cost in a form others can cite.

The CLI surface stays narrow. The space behind the router stays wide.

---

## Open discussions

These questions do not select an implementation. Each has one executable discussion task in [`TODO.md`](TODO.md#architectural-discussions). When a choice is recorded, follow [AGENTS.md — Documentation maintenance](AGENTS.md#documentation-maintenance).

### Instruction indexing and retrieval

Should instruction context be indexed and retrieved selectively rather than always loaded, and if so, what retrieval unit, relevance signal, safety floor, freshness rule, and recovery path prevent omission of applicable constraints?

→ TODO discussion task **Instruction indexing and retrieval** (`rnyddtdowi`).

### Layer 5 boundary

Where is the boundary between in-session history compression and cross-session memory? If distillation is part of ktx, what is distilled, when it runs, where it is stored, how later sessions consume it, and what role may external tools play without adding a required runtime or opaque behavior?

→ TODO discussion task **Layer 5 boundary** (`askdmcbmqv`).

### Trust, redaction, and audit

What threat model governs user-configured stages, scripts, and plugins; which secrets must be redacted from originals, compressed output, hashes, and derived context evidence; and what integrity and audit guarantees are required beyond per-record fingerprints while originals remain retrievable?

→ TODO discussion task **Trust, redaction, and audit** (`nopgfefdwe`).

### Optimization readiness margin

What minimum improvement, if any, must a controlled optimization qualification show before its result becomes ready and apply-eligible? If a margin applies, is it expressed as an absolute or relative runtime-token difference, a pair-consistency requirement, a noise estimate from repeated observations, or another rule, and how does it fit five-pair descriptive evidence that makes no causal or significance claim?

→ TODO discussion task **Optimization readiness margin** (`bzqxriruqd`).

### Optimization cost acceptance

Should apply eligibility for an optimization result depend on cost evidence in addition to runtime tokens per correct task? How should the existing benchmark acceptance result, unavailable cost, and a candidate whose available cost rises while its runtime tokens fall affect eligibility, the reported outcome, and next actions?

→ TODO discussion task **Optimization cost acceptance** (`fehjnqmrts`).

### Routed-profile optimization

Should configuration optimization be able to change the stages of profiles selected by command-prefix, command-regex, subcommand, or other-tool routes, not only `pipeline.default.stages`? If so, which controlled screening cases and qualification tasks must exercise each changed route, how are launch bounds and paid consent counted across several routes in one cycle, and how do preview, apply, and rollback scope a change to one routed profile?

→ TODO discussion task **Routed-profile optimization** (`uwuhoalkjq`).

### Workload-informed optimization targeting

May configuration optimization use retained aggregate tool-call evidence, such as volume by route, profile, and disposition, to choose which profile to qualify or to report the share of real traffic a result affects? If so, which aggregates are permitted before content-derived retention is broadened, what collection coverage is required before such a share is reported, and how is the reported scope kept separate from the controlled qualification claim?

→ TODO discussion task **Workload-informed optimization targeting** (`vsbpexziab`).

### Claude Code model telemetry

Should ktx collect per-model-step token and cost telemetry from Claude Code? If so, which runtime-originated source is authoritative, how are its fields normalized into the existing telemetry identity and token buckets, which version is pinned, and how does it relate to the summary and cache-share contracts that today admit only the pinned OpenCode runtime?

→ TODO discussion task **Claude Code model telemetry** (`guiiezgezj`).

### Command surface pairs

Should the command surface move to three symmetric pairs: text read and write, compress and decompress as pipe filters, and JSON get and set? If so, what does each command accept and emit, does piped compression retain the original, is an agent priming command needed beside the bundled skill, may recovery inside a compound command be treated differently from a direct one, and how do existing callers migrate while the surface stays stable?

→ TODO discussion task **Command surface pairs** (`gzwgisdpzn`).

### Hook time limit and commits

Should one time limit cover a whole hook, including process start, stdin, configuration loading, waiting for the database, and disk syncs, or should each step keep its own? If one limit applies, what happens to the call when it runs out? May a hook accept source, artifact, and disposition in fewer commits, so that a slow disk delays waiting hooks less, and which durability and retry guarantees must stay?

→ TODO discussion task **Hook time limit and commits** (`wkqvhlzbnd`).

---

## Document maintenance

See [AGENTS.md — Documentation maintenance](AGENTS.md#documentation-maintenance).

Until discussions are resolved, treat this file as the map of intent—not the blueprint.
