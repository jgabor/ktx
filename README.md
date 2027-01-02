# ktx

Make your coding agent measurable and cheaper.

ktx is a command-line tool that records what your coding agent does and shrinks
the tool output it sends to the model. It is one Go binary, with no daemon, SDK,
or code changes to your agent.

- **Measure.** Record sessions and tool calls, with tokens and cost when the
  agent runtime reports them.
- **Compress.** Strip color codes, keep the ends of long logs, compact JSON,
  and more, through adapters for OpenCode, Claude Code, and Codex.
- **Recover.** Every original is stored. `ktx read` returns it byte for byte.
- **Check first.** Replay recordings offline, compare configs in live runs, or
  let `ktx optimize` qualify, apply, and roll back a change.

Recordings stay on your machine. ktx uses the network to fetch the
[models.dev](https://models.dev) price list (when its cache is empty, or on
`ktx prices update`), to install plugins with `ktx init`, and to run live
benchmarks, which call your model provider.

## Results

Real use over the 7 days to January 2, 2027, with the default profile: 6,735
recorded `Bash` tool calls, of which 848 were compressed.

| Measure                       | Tokens        |
| ----------------------------- | ------------- |
| **Net cut** (about 12%)       | about 822,500 |
| Original output               | 7,051,990     |
| Sent to the model (16.1% cut) | 5,917,372     |
| Cut text fetched again        | 308,351       |

Token counts are estimates. Extra model turns spent fetching text again are not
counted, and OpenCode calls are not included. Get your own figures with:

```bash
ktx stats breakdown --window 168h --format text
ktx stats refetch --window 168h --format text
```

More measurements are in [benchmarks](docs/benchmarks.md).

## Install

ktx runs on Linux only. Building it needs Go 1.26.12 or newer.

```bash
go install github.com/jgabor/ktx/cmd/ktx@latest
```

From a checkout, `mage build` puts the binary in `build/ktx`.

## Quick start

### 1. Record a session

Put `ktx run` in front of any agent command:

```bash
ktx run opencode run --format json "What is 2+2?"
ktx list --format text
```

```text
ID                AGENT     STARTED                   ENDED                TOOL_CALLS  TOKENS  COST  MODEL
vhlttrsjwnahnrlm  opencode  2027-01-02T14:32:19.14Z   2027-01-02T14:32:25  0           -       -     -
```

`ktx get <session-id> --format text` shows one session. Once an adapter records
tool calls, `ktx stats` ranks them by delivered tokens. It hides groups with
fewer than 2 calls or 50 tokens.

In a terminal, `ktx run` needs readable procfs, subreaper support, `pidfd_open`,
and `waitid(P_PIDFD)`, which most Linux 5.4+ kernels have. If one is missing, it
stops with an error before starting your command. Runs outside a terminal do not
need them. See
[terminal cancellation](.agents/skills/ktx/references/cli.md#terminal-cancellation).

### 2. Connect your agent

| Agent                       | Command             | What you get                                                   | Guide                                         |
| --------------------------- | ------------------- | -------------------------------------------------------------- | --------------------------------------------- |
| OpenCode 2.5.1 or later 2.x | `ktx init opencode` | Compression, model step token counts, and a statistics sidebar | [OpenCode](docs/guides/opencode-telemetry.md) |
| Claude Code                 | `ktx init claude`   | Bash output compression, a savings band, and a `/ktx` pane     | [Claude Code](docs/guides/claude-code.md)     |
| Codex                       | `ktx init codex`    | Compression and a stats skill. Trust the hook in `/hooks`      | [Codex](docs/guides/codex.md)                 |

Each guide covers updates, uninstall, and troubleshooting.

### 3. Turn on compression

Without a config file, output passes through unchanged. Create
`~/.config/ktx/ktx.toml` (or `$XDG_CONFIG_HOME/ktx/ktx.toml`):

```toml
[pipeline.default]
stages = ["strip-ansi", "dedup-blank", "normalize", "keep-ends:100:50"]
recover_footer = true
```

```bash
ktx config show --format text
```

With `recover_footer = true`, compressed output ends with a hint the agent can
follow:

```text
[ktx] output compressed: 2815 bytes (56% reduction) • get full output with `ktx read ugrpgrcvdrbhbaby`
```

`ktx read` prints the original output, and ktx does not compress a call that
only reads it back. [`ktx.example.toml`](ktx.example.toml) has more stages and
routes, and the [pipelines guide](docs/guides/pipelines.md) explains them.

### 4. Tune safely

```bash
ktx optimize --format text
ktx optimize show <result-id> --format text
```

The default run is offline: no model calls and no config changes. A result can
be applied only after a paid live check, which needs a model, Docker, an
OpenCode login, and a `ktx-bench` image
[built from the same ktx release](docs/guides/pipelines.md#explicit-controlled-live-qualification):

```bash
ktx optimize --live --model provider/name --format text
ktx optimize apply <result-id> --dry-run
ktx optimize apply <result-id>
ktx optimize rollback <result-id>
```

The live check runs built-in tasks, not your workload. It stops after 24 agent
launches, which does not cap what your provider charges. `ktx optimize` changes
only `pipeline.default.stages`, only when you run `apply`. See
[config optimization](docs/guides/pipelines.md#configuration-optimization).

## More

Run `ktx --help` for all commands. Recordings live in
`~/.local/share/ktx/ktx.db` (under `$XDG_DATA_HOME` when set), and `KTX_DB`
selects another file. ktx upgrades a supported older database on first use. If
the database is newer than your ktx, install a newer ktx. See
[database safety](docs/reference/database-safety.md).

- [Documentation index](docs/README.md), including
  [logging](docs/guides/logging.md)
- [Development](docs/development.md)
- [`ARCHITECTURE.md`](ARCHITECTURE.md): design intent
- [`AGENTS.md`](AGENTS.md): conventions for coding agents

## License

[MIT](LICENSE)
