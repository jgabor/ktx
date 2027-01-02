# Developing ktx

For everyday use, start with the [README](../README.md).

## Build and verify

```bash
mage build           # build build/ktx
mage check           # the default target
mage verify          # the same checks CI runs
mage opencodePackage # build the OpenCode package in plugins/opencode
mage replayFixture   # quick offline check of the retained replay fixture
mage benchResults    # rewrite the offline tables in docs/benchmarks.md
```

Without Mage, use `go build -o build/ktx ./cmd/ktx`. A bare
`go build ./cmd/ktx` drops the binary in the repository root.

| Target        | Runs                                                                                                                                                         |
| ------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `mage check`  | build, test, schema-readiness verifier tests, generated-adapter gate, OpenCode package tests, benchmark table check, vet (also for `GOOS=windows`), and lint |
| `mage verify` | `mage check`, `govulncheck`, and the portable replay gate                                                                                                    |

CI runs `mage verify` on pull requests, `main`, and release tags. Windows is compile-checked
only.

### Requirements

- The Go version in `go.mod`, Mage, `golangci-lint`, and `govulncheck` for
  `mage verify`.
- `python3`, Bun, and Node 22.18 or newer (23.6 or newer on the 23 line).

Mage resolves `node` and `bun` before it isolates a run. Set `KTX_TEST_NODE` or
`KTX_TEST_BUN` to an absolute path to pick a specific executable.

Tests run the OpenCode package's `plugins/opencode/server.ts` from the checkout,
on Node and on Bun. Benchmarks run the same file with a small event collector,
`tools/bench/opencode-plugin`, around it. The binary embeds both so
`ktx optimize --live` works without a checkout, and never installs them.

### Database isolation

Development and CI checks never touch your ktx database. See the
[database safety contract](reference/database-safety.md).

Mage targets also clear git's repository variables such as `GIT_DIR`, which hooks
export. A direct `go test` does not, so tests should use a fake `git` or clear
these variables.

The pre-push hook runs `mage test`, with race tests and Mage regressions.
Automatic lint fixes run only in the pre-commit hook.

### Extra engineering evidence

`KTX_ENGINEERING_EVIDENCE_DIR=<new-directory> mage engineeringVerify` keeps
component, load, and blocked-decompression reports in a hash manifest. It
requires correctness, exact reconciliation, and supported-lock checks. It does
not add a timing gate. See
[durable engineering verification](reference/critical-path-performance.md#durable-engineering-verification).

### Schema release gate

Schema releases have a production-scale gate outside `mage check`. Prepare the
disposable 3.2 GB fixture as in the
[schema readiness contract](reference/schema-readiness.md#schema-release-gate),
then run:

```bash
env -u KTX_DB \
  KTX_SCHEMA_RELEASE_WORK_ROOT="$root/work" \
  KTX_SCHEMA_RELEASE_REPORT="docs/evidence/schema-readiness/schema-readiness-release.json" \
  mage schemaReleaseGate
```

The report passes only after a complete run. A failed run writes
`schema-readiness-release.json.attempt.failed.json` beside it and leaves the
passing report in place.

## Developing the plugins

Two targets switch a machine between your checkout and the release:

```bash
mage install         # build ktx from the checkout and use the checkout's plugins
mage installRelease  # go install the latest release and use released plugins
```

| Agent       | Source                                                        | `mage install`               | `mage installRelease`               |
| ----------- | ------------------------------------------------------------- | ---------------------------- | ----------------------------------- |
| Claude Code | `plugins/ktx`                                                 | `ktx` marketplace = checkout | marketplace = `jgabor/ktx`          |
| Codex       | `plugins/codex`, listed in `.agents/plugins/marketplace.json` | `ktx` marketplace = checkout | marketplace = `jgabor/ktx`          |
| OpenCode    | `plugins/opencode`                                            | the checkout folder          | `@jgabor/ktx` pinned to the release |

- A `ktx` marketplace that points elsewhere is replaced.
- Claude Code loads `plugins/ktx` in place, so edits apply after
  `/reload-plugins`. `claude plugin validate` warns that the plugin has no
  version; that is deliberate. `mage claudePluginCheck` validates and tests it.
- Codex and OpenCode change only when already set up for ktx. Without `claude`
  or `codex` on `PATH`, that agent is skipped. OpenCode older than 2.5.1 is
  skipped too.
- For a first Codex install from a checkout: `mage install`, then
  `codex plugin marketplace add /path/to/ktx`, then `ktx init codex`.
- The `jgabor/ktx` marketplaces follow the default branch, so a released binary
  can run with a newer Claude Code or Codex plugin.
- `mage installRelease` stops before installing anything if the latest release
  has no Codex plugin or OpenCode package, or npm lacks that package.

## Releasing

A release is a signed tag `vX.Y.Z`. ktx reports its version from Go build info.

1. Move the `[Unreleased]` entries in `CHANGELOG.md` under the new version and
   commit.
2. Tag the commit and push the tag:

   ```bash
   git tag -s vX.Y.Z -m "ktx vX.Y.Z"
   git push origin vX.Y.Z
   ```

3. Wait for the tag's CI run. After `verify` passes, `opencode-package` packs
   `@jgabor/ktx@X.Y.Z`, and `publish-opencode-package` publishes that tarball.
   Re-running the publish job after a success skips the publish.
4. Confirm the versions match:

   ```bash
   npm view @jgabor/ktx version     # X.Y.Z
   go install github.com/jgabor/ktx/cmd/ktx@vX.Y.Z
   ktx --version                    # vX.Y.Z
   ktx init opencode --show         # the entry is @jgabor/ktx@X.Y.Z
   ```

   The npm package page shows provenance, whose commit should match
   `git rev-list -n 1 vX.Y.Z`.

Only a pushed tag of exactly `vX.Y.Z` publishes; any other `v` tag fails the pack
job. Other pushes and pull requests pack a prerelease version and run
`npm publish --dry-run`. Both paths run `mage opencodePackageContents`.
`plugins/opencode/package.json` has no `version`; the pack job sets it.

### npm trusted publishing

No npm token is stored in GitHub. The publisher is configured on npmjs.com:

| Setting         | Value                                                 |
| --------------- | ----------------------------------------------------- |
| Organization    | `jgabor`                                              |
| Repository      | `ktx`                                                 |
| Workflow        | `ci.yml`                                              |
| Environment     | `npm-publish`, which admits only `v*` tags            |
| Allowed actions | `npm publish`                                         |
| Package access  | Require two-factor authentication and disallow tokens |
| npm version     | 11.5.1 or newer (the publish job checks)              |

A new or replaced configuration expires unless its first publish succeeds within
two days.

## Benchmarking

The [benchmarking guide](guides/benchmarking.md) owns replay, screening, live
comparisons, and archive inspection, and
[results](benchmarks.md) are on their own page. Named pipelines, tasks, and
corpus fixtures live in [`tools/bench`](../tools/bench).

Live comparisons call a real model and cost money. Start with the free
preflight, which returns before task loading:

```bash
./build/ktx bench compare --preflight --build --spec prompt-cache-token-hit-rate --task crossfile-nav --format json

./build/ktx bench compare \
  --spec prompt-cache-token-hit-rate \
  --model openai/gpt-6-luna \
  --variant high \
  --task crossfile-nav \
  --baseline passthrough \
  --candidate conservative-a \
  --cache-control observed \
  --warmup 1 \
  --rounds 5
```

These comparisons emit summary schema 5 under the
[`cache-reuse-v2` contract](reference/cache-reuse-metric-contract.md) and make no
provider-internal claims.

## Where to go next

- [Documentation index](README.md)
- [`ARCHITECTURE.md`](../ARCHITECTURE.md) for design intent
- [Decisions](decisions.md) for settled choices
- [`AGENTS.md`](../AGENTS.md) for working conventions
