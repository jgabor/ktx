# Codex integration

One `ktx` plugin compresses tool output before Codex reads it and reports ktx's
savings on request. It targets Codex 0.163.0 and needs ktx v0.2.0 or newer.

## Install

Install ktx first, so it is on your `PATH`:

```bash
go install github.com/jgabor/ktx/cmd/ktx@latest
ktx init codex
```

`ktx init codex` runs these commands, skipping steps already done:

```bash
codex plugin marketplace add jgabor/ktx
codex plugin add ktx@ktx
```

It keeps an existing marketplace named `ktx`, whatever its source. Without
`codex` on `PATH`, it prints the commands. There is no `--project` scope. To
install from a checkout, see [development](../development.md).

| Part  | What it does                                        |
| ----- | --------------------------------------------------- |
| Hook  | Runs `ktx hook` after every tool call               |
| Skill | `ktx:stats` shows the output of `ktx stats summary` |

Both run the `ktx` on your `PATH`, so upgrading ktx needs no plugin change.

## Trust the hook

Start a new Codex session, run `/hooks`, and trust the `ktx` hook. **Until then
ktx records and compresses nothing.** A changed hook needs trust again.

## Hooks from earlier ktx versions

Earlier versions added a hook to `~/.codex/hooks.json` or `./.codex/hooks.json`,
which would run ktx twice per call. `ktx init codex` removes those entries and
reports each file it changed:

```text
removed the earlier ktx hook from /home/you/.codex/hooks.json (1 entry)
```

- Only the exact commands ktx wrote are removed. Other hooks stay, and an empty
  file is deleted.
- The file is rewritten as indented JSON with sorted keys. Invalid JSON stops the
  install before anything changes.
- Codex tracks trust by hook position, so a hook after a removed one may need
  trust again.

## Check the install

```bash
ktx init codex --show
```

It reports whether the plugin is installed and enabled, its marketplace source,
which `ktx` is on your `PATH`, and any leftover hook. It exits 2 when the plugin
is not installed. It cannot tell whether you trusted the hook.

## Statistics

Ask Codex for ktx stats, or invoke the `ktx:stats` skill. The figures cover every
runtime ktx records (OpenCode, Codex, Claude Code, and `ktx run`), not only the
current session.

## Update

```bash
codex plugin marketplace upgrade ktx
codex plugin add ktx@ktx
```

Codex shows the version as `local`. Start a new session afterwards, and trust the
hook again if asked.

## Uninstall

```bash
ktx init codex --uninstall
```

This removes the plugin, the `ktx` marketplace, and any earlier ktx hook. It
exits 2 when there is nothing to remove.

## Troubleshooting

| Problem                                            | Fix                                                                                                  |
| -------------------------------------------------- | ---------------------------------------------------------------------------------------------------- |
| Plugin missing                                     | Run `ktx init codex --show`, then `ktx init codex`                                                   |
| Nothing is recorded                                | Trust the `ktx` hook in `/hooks`                                                                     |
| Hook fails                                         | Add ktx's folder (for `go install`, usually `~/go/bin`) to the `PATH` Codex starts with, and restart |
| Installed from a folder other than `plugins/codex` | Run `ktx init codex --uninstall`, then use a ktx source that has `.agents/plugins/marketplace.json`  |
| `codex plugin list` does not show `ktx@ktx`        | Run `ktx init codex` again. Earlier hooks are kept, so recording continues                           |
| An earlier hook could not be removed               | Delete that ktx entry from the named file by hand                                                    |
| Output is unchanged                                | Check `[pipeline.default]` or your routes. Without a config file, output passes through              |
