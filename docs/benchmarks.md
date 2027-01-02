# Benchmarks

Offline tables between markers are written by `mage benchResults`, and
`mage check` fails when they are stale. The other tables are updated by hand.

## Environment

For the timing tables:

| Item         | Value                                             |
| ------------ | ------------------------------------------------- |
| CPU          | AMD Ryzen 7 9800X3D, 8 cores, 16 threads          |
| Memory       | 30 GiB                                            |
| OS           | Arch Linux, kernel 7.3.9-2-cachyos                |
| Go           | 1.27.5                                            |
| CPU governor | `powersave`                                       |
| Load         | Other work was running, load average about 6 to 9 |
| Measured     | January 2, 2027                                   |

## Real use

One user's recorded `Bash` tool calls, 7 days to January 2, 2027.

| Measure                             |         Value |
| ----------------------------------- | ------------: |
| Recorded calls                      |         6,735 |
| Compressed calls                    |           848 |
| Original tokens                     |     7,051,990 |
| Delivered tokens                    |     5,917,372 |
| Cut                                 |         16.1% |
| Tokens fetched again                |       308,351 |
| Net saved, after fetching again     | about 822,500 |
| Net saved, share of original tokens |     about 12% |

```bash
ktx stats breakdown --window 168h --format text
ktx stats refetch --window 168h --format text
```

This is private data that others cannot reproduce; run the commands on your own.
Tokens are estimates, OpenCode calls are not included, and net savings cover only
the calls that could be checked for refetching.

## Live comparison

`keep-ends-mid` against `passthrough`, model `openai/gpt-6-luna` at `high`,
OpenCode 2.6.7.

| Measure                         | `passthrough` | `keep-ends-mid` |
| ------------------------------- | ------------: | --------------: |
| Cached-input share              |       pending |         pending |
| Estimated cost per correct task |       pending |         pending |
| Correct answers                 |       pending |         pending |

```bash
ktx bench compare \
  --spec prompt-cache-token-hit-rate \
  --model openai/gpt-6-luna \
  --variant high \
  --task crossfile-nav \
  --baseline passthrough \
  --candidate keep-ends-mid \
  --cache-control observed \
  --warmup 1 \
  --rounds 5
```

This calls a provider and can cost money. See
[benchmarking](guides/benchmarking.md#canonical-benchmark-workflow). One task and
one model say nothing about other workloads.

## Compression on the built-in corpus

The corpus is synthetic filler with unique lines, so cutting wins big. A saving
only counts if the planted facts stay visible.

`ktx.example.toml`:

<!-- bench:corpus:begin -->

| File              | Raw bytes | Delivered bytes | Saved | Facts visible |
| ----------------- | --------: | --------------: | ----: | ------------: |
| `build_log.txt`   |   149,843 |           5,171 | 96.5% |        1 of 1 |
| `search_hits.txt` |   100,031 |           8,889 | 91.1% |        0 of 1 |
| `src_alpha.txt`   |   119,722 |           9,276 | 92.3% |        2 of 3 |
| `src_beta.txt`    |   119,677 |           9,127 | 92.4% |        2 of 3 |
| `src_gamma.txt`   |   119,722 |           9,276 | 92.3% |        2 of 3 |
| Total             |   608,995 |          41,739 | 93.1% |       7 of 11 |

<!-- bench:corpus:end -->

Each pipeline in `tools/bench/pipelines`, same files:

<!-- bench:pipelines:begin -->

| Pipeline                 | Raw bytes | Delivered bytes | Saved | Facts visible |
| ------------------------ | --------: | --------------: | ----: | ------------: |
| `aggressive-head`        |   608,995 |           7,948 | 98.7% |       3 of 11 |
| `aggressive-keep-ends`   |   608,995 |          10,374 | 98.3% |       7 of 11 |
| `conservative-a-recover` |   608,995 |          19,312 | 96.8% |       7 of 11 |
| `conservative-a`         |   608,995 |          18,782 | 96.9% |       7 of 11 |
| `keep-ends-mid`          |   608,995 |          41,209 | 93.2% |       7 of 11 |
| `passthrough`            |   608,995 |         608,995 |  0.0% |      11 of 11 |
| `sanitize`               |   608,995 |         608,995 |  0.0% |      11 of 11 |

<!-- bench:pipelines:end -->

```bash
mage benchResults
```

This does not show whether an agent still solves its task.

## Configuration screen

Four generated tool outputs, each with required facts. A configuration advances
to live comparison only if the facts pass and it saves bytes.

<!-- bench:screen:begin -->

| Configuration      | Raw bytes | Delivered bytes | Saved | Facts pass | Advances |
| ------------------ | --------: | --------------: | ----: | ---------- | -------- |
| `passthrough`      |    28,672 |          28,672 |  0.0% | yes        | no       |
| `keep-ends-100-10` |    28,672 |          19,459 | 32.1% | yes        | yes      |
| `keep-ends-100-50` |    28,672 |          22,019 | 23.2% | yes        | yes      |
| `keep-ends-50-10`  |    28,672 |          16,003 | 44.2% | no         | no       |
| `keep-ends-73-1`   |    28,672 |          17,155 | 40.2% | yes        | yes      |

<!-- bench:screen:end -->

```bash
mage benchResults
```

Passing the screen does not show that a configuration is good on real output.

## In-process cost

Microseconds per operation on generated plain text, median of three runs.

| Component                    | 1 KiB | 64 KiB | 1 MiB |
| ---------------------------- | ----: | -----: | ----: |
| Parse a hook event           |   4.5 |    132 | 2,178 |
| Load a config file           |  16.7 |    566 | 8,718 |
| Route a call                 |   1.3 |   65.3 |   980 |
| Run a five-stage pipeline    |   2.6 |   70.9 | 1,141 |
| Store a call in the database | 1,871 |  2,382 | 8,369 |

```bash
mage componentBench
```

These parts do not add up to the latency of one `ktx hook` process.

## Hook latency

One `ktx hook` process per call with a 4 KiB output. Each round starts the given
number of hooks at once, beside one reader. Median of three runs.

| Hooks at once | p50 ms | p95 ms | Hooks per second | Failures |
| ------------: | -----: | -----: | ---------------: | -------: |
|             1 |   10.5 |   10.5 |               65 |       0% |
|             2 |   15.7 |   15.7 |               98 |       0% |
|             4 |   20.9 |   26.4 |              130 |       0% |
|             8 |   36.7 |   51.9 |              153 |       0% |
|            16 |   62.6 |  100.9 |              158 |       0% |
|            32 |  103.7 |  179.7 |              170 |       0% |

```bash
mage loadBench
```

This measures one machine and does not set a latency limit.
