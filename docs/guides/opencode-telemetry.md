# OpenCode integration

The `@jgabor/ktx` OpenCode plugin compresses tool output before the model reads
it, records token counts for each model step, and shows ktx statistics in the
sidebar.

ktx needs OpenCode 2.5.1 or a later stable 2.x. What the plugin records is in the
[OpenCode telemetry reference](../reference/opencode-telemetry.md).

OpenCode 1 is not supported. The last package it loads is `@jgabor/ktx@0.2.0`,
which still works with a newer `ktx` binary:

```bash
opencode plugin -g -f @jgabor/ktx@0.2.0
```

## Install

Install ktx first, so it is on the `PATH` OpenCode starts with:

```bash
go install github.com/jgabor/ktx/cmd/ktx@latest
ktx init opencode
```

| Scope   | Command                       | Config                                                                                    |
| ------- | ----------------------------- | ----------------------------------------------------------------------------------------- |
| Global  | `ktx init opencode`           | `$XDG_CONFIG_HOME/opencode`, or `~/.config/opencode`                                      |
| Project | `ktx init opencode --project` | The project's config file, in its root or `.opencode`; `./opencode.json` when it has none |

One entry in the `plugins` list loads both parts: `./server` (compression and
telemetry) and `./tui` (sidebar). The global install runs `opencode plugin add`.
OpenCode has no command for a project, so ktx adds that entry itself. Restart
OpenCode afterwards.

The package is pinned to your ktx release, so ktx v0.3.0 installs
`@jgabor/ktx@0.3.0`. A ktx without a release number (`dev` or a pseudo-version)
installs the unpinned package and says so. It keeps an existing checkout folder
entry.

If npm has no package for your release yet, run `mage install` from a ktx
checkout, which points OpenCode at `plugins/opencode` (see
[development](../development.md)).

### What ktx changes in your config

- It adds its own entry, and removes its own entries before adding a different
  one or on `--uninstall`. This includes entries an OpenCode 1 setup left in the
  old `plugin` list, `tui.json`, and `cli.json`.
- Every other entry, comment, and byte stays as it was.
- Install deletes a `plugins/ktx.ts` that an earlier ktx generated. A `ktx.ts`
  ktx did not generate stays.
- If the install fails, ktx restores every config file. If the restore also
  fails, it names the files and the step to do by hand.
- A malformed config file, or an unsupported OpenCode, stops the command before
  anything changes.
- Without `opencode` on `PATH`, ktx changes nothing and prints the steps.

If you used the separate `opencode-ktx` sidebar, remove its entry from
`cli.json`, or OpenCode shows two ktx panels.

## Update

After you upgrade ktx, run `ktx init opencode` again to move the pin, then
restart OpenCode.

## Check and uninstall

```bash
ktx init opencode --show
ktx init opencode --uninstall
```

Add `--project` to limit either to the current project. `--show` reports ktx's
entries, a generated `ktx.ts`, whether the entries match this ktx, and the `ktx`
on `PATH`. It does not show whether OpenCode loaded the plugin. Both exit 2 when
there is nothing to report or remove. Neither needs `opencode` on `PATH`.

## Environment and `ktx run`

The plugin picks one `ktx` from `PATH` at startup and keeps that path. OpenCode
usually runs plugins in a background service, so `PATH`, `KTX_DB`, and other
variables come from that service. After changing them, run:

```bash
opencode service restart
```

Under `ktx run`, the wrapper records the session and the plugin stays out of the
way. To make that work, `ktx run` adds `--standalone` to OpenCode 2 sessions
unless you pass `--standalone` or `--server`. To have the plugin compress output
in a wrapped run, see
[collection runs](../reference/opencode-telemetry.md#ktx-run-and-collection-runs).

## Troubleshooting

| Problem                                   | Fix                                                                                                                 |
| ----------------------------------------- | ------------------------------------------------------------------------------------------------------------------- |
| Is ktx configured?                        | Run `ktx init opencode --show`                                                                                      |
| Entries do not match this ktx             | Run `ktx init opencode`, with `--project` for a project entry                                                       |
| Both scopes list the package              | Remove one, for example `ktx init opencode --project --uninstall`                                                   |
| "OpenCode is not supported"               | Upgrade OpenCode to 2.5.1 or later                                                                                  |
| `opencode plugin add` fails               | Config is unchanged. If npm lacks your release, use `mage install` from a checkout                                  |
| Plugin reports it is disabled             | Put `ktx` at a stable, readable path on `PATH`, then restart OpenCode and `opencode service restart`                |
| A new package version is not picked up    | Restart OpenCode                                                                                                    |
| `database-unavailable` on stderr          | Follow the correction it prints                                                                                     |
| Events rejected after an OpenCode upgrade | Compare with the [event shape](../reference/opencode-telemetry.md#model-step-events). Do not fill in missing values |

Telemetry and tool hook failures print to stderr and fail open: tool output is
unchanged and OpenCode carries on.
