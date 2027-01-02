# Benchmarks and repository development

## Commands

Select specs, tasks, and pipelines by ID;
focused compare and rank help list the current registry.
Use experiment IDs, not paths.

| Command                                                            | Effects                                                                                                                                                                 |
| ------------------------------------------------------------------ | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `ktx bench compare --preflight [--build] --spec <id> --task <id>`  | No database or archive, and no model/provider calls. `--build` mutates Docker image/build-cache state and may use the network to fetch base-image and dependency inputs |
| `ktx bench compare --spec <id> --model <model> --task <id>`        | Paid: model calls, provider charges, sensitive archive                                                                                                                  |
| `ktx bench rank --spec <id> --model <model> --task <id>`           | Paid, as compare                                                                                                                                                        |
| `ktx bench run <agent> <model> <task> --spec <id>`                 | Paid single run; writes the database                                                                                                                                    |
| `ktx bench run --replay <session-id>`                              | No model calls; write-capable database open                                                                                                                             |
| `ktx bench run --replay-file <path>`                               | Offline; no database                                                                                                                                                    |
| `ktx bench report [<id>]`                                          | Reads the database                                                                                                                                                      |
| `ktx bench export [--output <path\|->] <session-id>`               | Reads the database; writes a file or stdout                                                                                                                             |
| `ktx bench list`, `ktx bench show <id>`, `ktx bench validate <id>` | Read archives; does not open the ktx database                                                                                                                           |
| `ktx bench summarize <id>`                                         | Does not open the ktx database, but rewrites derived `summary.json`                                                                                                     |
| `ktx bench screen --population <path> --config <path>...`          | Offline config screening (also `--anchor-config`)                                                                                                                       |
| `ktx bench corpus generate [--output <directory>]`                 | No database; writes generated corpus files                                                                                                                              |

"No database" does not mean free, offline, or side-effect free.

## Workflow

Run preflight, then compare or rank, then list, show, and validate. Summarize only
when you want to regenerate, then validate again.

```bash
./build/ktx bench compare --preflight --build --spec prompt-cache-token-hit-rate --task crossfile-nav --format json

./build/ktx bench compare \
  --spec prompt-cache-token-hit-rate \
  --model openai/gpt-6-luna \
  --variant high \
  --task crossfile-nav \
  --cache-control observed \
  --warmup 1 \
  --rounds 5
```

Preflight returns before task loading and needs no auth. The image runs a pinned
OpenCode 2 version.

Specs: `exact-match`, `prompt-cache-token-hit-rate` (summary schema 5,
`cache-reuse-v2`), and `recovery-aware-comparison`. Archives from earlier
methodologies, schemas, or OpenCode versions do not validate. They are
static history, and listing them is not validation. Never rewrite or delete them.

## Claims

- Report quality together with cost or token movement.
- Only measured-warm attempts are headline evidence; under five per side is
  exploratory.
- Cache figures are descriptive runtime evidence. They show no significance,
  causality, or provider-internal behavior. `--cache-control isolated` is not
  supported.
- Prefer usable complete reported cost, otherwise a labeled whole-cohort API
  estimate. Unknown cost is not zero. No invoice or billing proof is needed. Judge
  validity, cost availability, target success, and recommendation eligibility
  separately. Use `--current-cost` views for this rule.
- Experiment directories, and replay files, can hold source, prompts, and secrets.
  Share only a reviewed copy.

Details:
[benchmarking](https://github.com/jgabor/ktx/blob/main/docs/guides/benchmarking.md).

## Build and verify

```bash
mage build      # build/ktx
mage check      # test, vet, lint, build
mage verify     # check, govulncheck, portable replay gate
mage install    # dev ktx on PATH
```

Without Mage, use `go build -o build/ktx ./cmd/ktx`; never bare `go build
./cmd/ktx`, which drops a binary in the repository root. `mage verify` is the
authoritative gate and needs `golangci-lint` and `govulncheck`. Linux gates must
run natively; cross-compiling does not replace them.

`KTX_ENGINEERING_EVIDENCE_DIR=<new-directory> mage engineeringVerify` adds
optional load evidence. It keeps reports and a hash manifest, requires load
correctness, reconciliation, and supported-lock checks, and keeps timing
descriptive. Schema releases need a separate gate, described in
[schema readiness](https://github.com/jgabor/ktx/blob/main/docs/reference/schema-readiness.md).

Outside Mage, set disposable HOME and XDG paths and unset `KTX_DB`.

## Repository work

Read `AGENTS.md` first. Do not implement an unresolved architecture question.
Keep changes small and stdlib-first. When behavior changes, update command help,
`README.md`, `ktx.example.toml`, the `docs/` guides and reference, and this skill.
