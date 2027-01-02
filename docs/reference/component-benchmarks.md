# Component benchmark measurements

`mage componentBench` is a developer-only runner. It adds no `ktx` command,
changes no `ktx bench` semantics, and makes no performance claim. To keep its
report with the load report, use
[durable engineering verification](critical-path-performance.md#durable-engineering-verification).

```sh
mage componentBench > component-bench.json
```

Mage gives it a fresh disposable root. For a manual run, use `ktx_verify` from
the [database safety contract](database-safety.md#hermetic-development-and-ci-verification):

```sh
ktx_verify go run ./tools/componentbench > component-bench.json
```

## Workloads and cases

The runner generates fixed 1024-byte, 65536-byte, and 1048576-byte workloads
for `plain-text`, `json`, and `ndjson`. Each result records the stable workload
name, byte count, generator seed, and SHA-256 hash.

It measures these components for every workload:

| Component           | Ordinary case                     | Adverse case                            |
| ------------------- | --------------------------------- | --------------------------------------- |
| Parser              | Accepted tool event               | Malformed event                         |
| Configuration       | Valid TOML                        | Malformed TOML                          |
| Router              | Matched route                     | Malformed command input                 |
| Each built-in stage | Valid stage input                 | Malformed input                         |
| Complete pipeline   | Transforming pipeline             | Passthrough and failing-stage pipelines |
| Persistence         | Accepted temporary-database write | Rejected temporary-database write       |

Persistence uses only a database created beneath the runner's temporary root.
It does not resolve `KTX_DB`, create product telemetry, or alter the product
database schema.

### Focused `ktx read` and `ktx decompress`

Both production paths are measured on fixed records of 1024, 65536, 1048576,
and 2097152 bytes, recording latency, allocated bytes, and allocation count.
Their `KTX_DB` points only below the runner's temporary root. The `ktx read`
measurement first checks that the printed text equals the stored original.
Compare only reports from versions that print the same output.

## Result contract

The JSON document has `schema_version: 3`, with `started_at`, `finished_at`, and
`duration_nanoseconds`, plus Go version, operating system, architecture,
processor, and filesystem. Each benchmark has one warm-up and five measured
samples with minimum, median, maximum, and mean. A sample reports operations,
processed bytes, latency, throughput, allocated bytes, and allocations.

Compare distributions only when workload and machine match. They are not timing
gates.
