# @jgabor/ktx

The OpenCode plugin for [ktx](https://github.com/jgabor/ktx). It compresses tool
output, records model step token counts, and shows ktx statistics in the
sidebar. It runs the `ktx` binary on your `PATH` and carries no copy of it.

## Install

```bash
go install github.com/jgabor/ktx/cmd/ktx@latest
ktx init opencode            # globally
ktx init opencode --project  # or only in the current project
```

This pins the package to your ktx release. After you upgrade ktx, run
`ktx init opencode` again. Use `--show` to check the entry and `--uninstall` to
remove it.

The package supports OpenCode `>=2.5.1 <3`. On OpenCode 1, use
`@jgabor/ktx@0.2.0`.

See the
[OpenCode guide](https://github.com/jgabor/ktx/blob/main/docs/guides/opencode-telemetry.md)
for details and troubleshooting.

## License

MIT. See [LICENSE](LICENSE).
