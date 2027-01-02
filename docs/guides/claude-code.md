# Claude Code integration

One `ktx` plugin compresses Bash output before Claude reads it and shows ktx's
savings inside Claude Code. It targets Claude Code 2.1.304. The band and pane
need 2.1.287 or newer and use an early access API that a later release can
change.

## Install

Install ktx first, so it is on your `PATH`:

```bash
go install github.com/jgabor/ktx/cmd/ktx@latest
ktx init claude
```

`ktx init claude` runs these commands, skipping steps already done:

```bash
claude plugin marketplace add jgabor/ktx
claude plugin install ktx@ktx
```

It keeps an existing marketplace named `ktx`, whatever its source, and never
edits your Claude Code settings files. Without `claude` on `PATH`, it prints the
commands. There is no `--project` scope. Then start a new session, or run
`/reload-plugins`. Inside Claude Code, you can also install in one step with
`/plugin install ktx --marketplace jgabor/ktx`.

| Part | What it does                                                 |
| ---- | ------------------------------------------------------------ |
| Hook | Runs `ktx hook --runtime claude-code` after each Bash call   |
| Mod  | Polls `ktx stats summary` and shows a band and a `/ktx` pane |

Both run the `ktx` on your `PATH`. The mod needs ktx v0.1.0 or newer, and with
an older release the band says to upgrade.

`ktx init claude --show` reports whether the plugin is installed and enabled, its
marketplace source, and which `ktx` is on your `PATH`. It exits 2 when the
plugin is not installed. It cannot tell whether a running session loaded it.

## Update

After you upgrade ktx, start a new session or run `/reload-plugins`. The plugin
has no version number, so every change on the main branch is an update:

```bash
claude plugin update ktx@ktx
```

You can also turn on auto-update under `/plugin` > Marketplaces.

## What gets compressed

Only the standard output of Bash calls. ktx stores the original, runs your
pipeline, and replaces `stdout` in the tool result. Other fields are unchanged.

- Routes match these calls with `tool = "Bash"` (case-sensitive). To keep
  instruction files whole in commands such as `cd x && cat AGENTS.md`, add a
  [`command_regex` route](pipelines.md#matching-anywhere-in-a-command).
- Background commands, images, interrupted calls, output that is not plain text,
  and output too long for Claude Code are recorded as passthrough.
- Failed calls are not recorded.
- If the hook fails, Claude reads the original output.
- A call that is only `ktx read <id>`, `ktx get <id>`, or `ktx decompress <id>`,
  optionally with `2>&1`, is never compressed. Pipes such as
  `ktx read <id> | head` are.

### Very long output

Above about 30,000 characters (the default), Claude Code saves the output to a
file and shows Claude a path and preview, whatever the hook returns. ktx claims
no savings for these calls:

- ktx receives and stores only the cut version. The full output is in the file
  Claude Code names.
- They count in the call total but not in token totals or the saved share.
  `ktx stats summary` and `breakdown` report them as `replaced_by_runtime`.

Calls recorded by ktx v0.1.0 did not get this check, so stats that include them
can overstate savings.

## Band and /ktx pane

The band above the prompt refreshes every 10 seconds:

```text
ktx 15m: 46% saved · 1.2M→650k tok · 120/300 calls
```

Over the last 15 minutes, 46% of raw tokens were saved (1.2 million became
650 thousand), and 120 of 300 calls with output were compressed. `(stale)` means
the last refresh failed and the figures are old.

- `/ktx` opens or closes a one-line pane with buttons for 15, 30, and 60 minute
  windows. `/ktx 30` or `/ktx 30m` picks a window and opens it.
- The band hides while the pane is open, during surveys, and may be hidden by
  another mod's band.
- ktx remembers across sessions whether the pane was left open, and reopens it
  in interactive sessions. On a narrow terminal the band stays until you type
  `/ktx`. The window resets to 15 minutes.
- The mod does not run in `claude -p`.

The figures cover every runtime ktx records (OpenCode, Codex, Claude Code, and
`ktx run`), not only the current session.

## Status line without the mod

Add this to your `statusLine` command to show the saved share. It needs `jq`:

```bash
ktx stats summary --window 15m --format json 2>/dev/null | jq -r '
  if .calls.total_with_output == 0 then "ktx: no calls in 15m"
  elif .tokens.raw_estimated == 0 then "ktx 15m: — saved"
  else "ktx 15m: \(100 * (.tokens.raw_estimated - .tokens.delivered_estimated)
    / .tokens.raw_estimated | round)% saved" end'
```

Each run reads the ktx database, so keep the window short.

## Uninstall

```bash
ktx init claude --uninstall
```

This removes `ktx@ktx` and the `ktx` marketplace. It exits 2 when neither is
present.

## Troubleshooting

| Problem                                  | Fix                                                                                                                                                        |
| ---------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Nothing happens                          | Run `ktx init claude --show`. If the plugin is missing, run `ktx init claude`, then `/reload-plugins`                                                      |
| Hook error on every Bash call            | Add ktx's folder (for `go install`, usually `~/go/bin`) to the `PATH` Claude Code starts with, then restart it                                             |
| Band says `unavailable`                  | Run `ktx stats summary --window 15m --format json` to see the error                                                                                        |
| Band says ktx is too old                 | Upgrade ktx, then run `/reload-plugins`                                                                                                                    |
| Hook runs but output is unchanged        | Check `[pipeline.default]` or a `tool = "Bash"` route. Output where every line is JSON, such as from `seq`, stays whole unless a stage keeps it valid JSON |
| No model tokens or cost                  | Not collected from Claude Code. Only Bash calls and their compression are                                                                                  |
| You need to see hook runs or load errors | Start Claude Code with `claude --debug`                                                                                                                    |

To work on the plugin itself, see [development](../development.md).
