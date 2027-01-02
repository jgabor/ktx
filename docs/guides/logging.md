# Diagnostic logging

ktx can append one record to a JSONL log file when it cannot open its database.
File logging is off unless a `[logs]` section turns it on.

```toml
[logs]
level = "error"
path = "/absolute/path/to/ktx.log"
```

| Setting | Values                                                                                                                         |
| ------- | ------------------------------------------------------------------------------------------------------------------------------ |
| `level` | Required: `debug`, `info`, `warn`, `error`, or `off`                                                                           |
| `path`  | Optional absolute path. Default: `$XDG_STATE_HOME/ktx/ktx.log`, or `~/.local/state/ktx/ktx.log` when `XDG_STATE_HOME` is unset |

Invalid `[logs]` settings turn file logging off without affecting commands. A
TOML syntax error still fails configuration loading.

Logging is best-effort: one attempt, no retry. A failed write changes nothing
about stdout, stderr, exit status, or the database. New log files are private.
ktx refuses to write to a symlink, a non-regular file, a file with group or
other permissions, or the active database.

## Record fields

A `database-unavailable` record contains:

`timestamp`, `level`, `event`, `ktx_command`, `executable_path`,
`database_path`, `failure_class`, `operation_phase`, and
`elapsed_wait_nanoseconds`

Coordinator timeout records add:

- `coordinator_requested_mode`: `shared` or `exclusive`
- `coordinator_snapshot_available`: whether ktx could read `/proc/locks`
- `coordinator_blockers`: up to eight lock holders, each with `pid`, `mode`, and
  a `command` name from a fixed list (`unknown` if it cannot be verified)

Records never include tool payloads, database content, SQL, raw driver errors,
command line arguments, credentials, secrets, or arbitrary fields. Database
paths are sensitive and are retained.
