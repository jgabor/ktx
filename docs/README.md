# ktx documentation

Start with the [project README](../README.md) to install ktx, record a session,
and turn on compression.

## Guides

| Guide                                                | What it covers                                          |
| ---------------------------------------------------- | ------------------------------------------------------- |
| [OpenCode integration](guides/opencode-telemetry.md) | Install, update, and troubleshoot the OpenCode plugin   |
| [Claude Code integration](guides/claude-code.md)     | The plugin, the savings band and `/ktx` pane, and fixes |
| [Codex integration](guides/codex.md)                 | The plugin, hook trust, statistics, and fixes           |
| [Pipelines](guides/pipelines.md)                     | Compression stages, routing, and config optimization    |
| [Benchmarking](guides/benchmarking.md)               | Offline replay and live benchmark runs                  |
| [Diagnostic logging](guides/logging.md)              | The optional log file for database-unavailable errors   |
| [Development](development.md)                        | Build, test, release, and work on the plugins           |

## Results

[Benchmarks](benchmarks.md) holds the measured results and the commands that
regenerate them.

## Decisions

[Decisions](decisions.md) lists the choices that still apply, and why.

## Reference

| Page                                                                      | What it defines                                       |
| ------------------------------------------------------------------------- | ----------------------------------------------------- |
| [Stats and reports](reference/stats.md)                                   | Fields in `ktx stats` and report output               |
| [OpenCode telemetry](reference/opencode-telemetry.md)                     | What the OpenCode plugin records and rejects          |
| [Database safety](reference/database-safety.md)                           | Which commands read or write the database             |
| [Schema readiness](reference/schema-readiness.md)                         | Automatic upgrades of older databases                 |
| [Cache reuse metric](reference/cache-reuse-metric-contract.md)            | How prompt cache reuse is measured and what it claims |
| [Critical-path performance](reference/critical-path-performance.md)       | Rules for the hook and recording path                 |
| [Component benchmarks](reference/component-benchmarks.md)                 | The developer component measurement runner            |
| [Real-process load benchmarks](reference/real-process-load-benchmarks.md) | The developer load harness                            |
