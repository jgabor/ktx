# Decisions

The choices that still hold for ktx, and why. Open questions are in
[`ARCHITECTURE.md`](../ARCHITECTURE.md#open-discussions).

Do not reverse a **firm** decision unless the maintainer asks. A **provisional**
one may change when evidence does. An entry without a confidence is older than
that label; treat it as firm.

To add one, write the choice, a short reason, the date, and the confidence under
the right topic. To change one, edit it in place, update its date, and add a line
to [Replaced](#replaced) if the old choice is gone. Existing entries keep the ID
they had in git history; new ones need none.

## Product surface

- **Three ways in, one database.** A wrapper (`ktx run`), a sidecar
  (`ktx write`), and per-runtime hooks record to the same place. The wrapper
  passes the agent's output through untouched and prints one summary line to
  stderr. 2026-06-15, `czntnccmsn`
- **Small command tree.** Flat verbs for main actions, namespaces for managed
  things such as `plugin` and `bench`, and `ktx init` to install a runtime.
  2026-06-15, `qtxfuncnsf`
- **JSON by default, `--format text` for people.** Commands that print stored
  bytes or a raw value take no `--format`. Text by default would break scripts.
  2026-12-28, firm, `pccbsvboje` `pbtcuyflcj`
- **Exit 6 means a check ran and answered no.** It prints one stderr line saying
  why. Codes 1 to 5 mean the command could not do its job. A command group
  without a subcommand prints help on stderr and exits 1. An ID of the wrong kind
  exits 1 and names the right command; an unknown ID exits 2. 2026-12-28, firm,
  `pbtcuyflcj`
- **Say "record" for evidence and "database" for the SQLite file**, never
  "store". `KTX_DB` or `ktx db --path` overrides the path; there is no saved
  override. 2026-06-16, `ummbqnvkuq`
- **One user-level `ktx.toml`.** No project-level config and no custom language;
  external commands are the extension point. 2026-06-15, `juxcewxpkq`
- **No machine learning dependencies.** ML compressors can only be external
  stages that a user configures. 2026-06-24, `apvntkgayg`
- **The product and benchmark harness are Go.** SQLite holds product evidence;
  experiments are files. 2026-07-10, `ukduzdmvtv`
- **Linux only.** Other platforms are unverified, and compiling is not proof. Keep
  the non-Linux code. 2026-09-05, firm, `ygcysqxcfr`
- **Terminal-mode `ktx run` may require Linux process features** (procfs,
  subreaper, `pidfd_open`, `waitid(P_PIDFD)`). Without them it fails before
  starting the agent, because unsafe cleanup could signal the caller's processes.
  2026-09-05, firm, `llshvynohy`

## Records and identity

- **Two core tables.** `sessions` holds roll-ups, and `tool_calls` is
  append-only. Originals are never changed or deleted. 2026-06-16, `nolkshmbbp`
  `srbeduhnos`
- **Flat JSON for sidecar records.** ktx fills in the ID, session, hash, and
  timestamp, and never invents tokens, cost, latency, or model. 2026-06-19,
  `hitnzaijss` `oxifqusryj`
- **IDs are 16 lowercase letters.** Calls from a trusted runtime get an ID derived
  from runtime, session, and call ID, so retries converge. Everything else gets a
  random ID. Text supplied by a caller cannot claim to be trusted. 2026-07-15,
  firm, `lkgnylycwf` `nagdokqmhn` `yxlsglvpof`
- **First evidence wins.** An exact retry returns the first row and the first
  compressed artifact. Changed evidence under the same ID is a conflict.
  2026-07-15, firm, `yxlsglvpof`
- **Telemetry identity is runtime, session, message, and part.** The runtime
  version is evidence, not identity, so an upgrade does not duplicate events.
  2026-07-24, firm, `zeirngqgcl`
- **Absent is not zero.** Missing values stay unknown and are never filled from
  totals, config, docs, or prices. A reported zero stays zero. 2026-07-26, firm,
  `zcdzpzguri`

## Compression

- **Passthrough without a config.** Nothing is compressed until a `ktx.toml`
  configures it, and every compression can be reversed with `ktx decompress`.
  2026-06-24, `apvntkgayg`
- **Fail safe.** A stage that errors, times out, or empties its input is skipped,
  an unknown stage is skipped with a warning, and a result that is not smaller is
  dropped. The runner enforces this, not the stage. 2026-06-24, `apvntkgayg`
- **Known failures are not compressed.** `is_error` decides; `exit_code` is only
  diagnostic. 2026-06-26, `hvsmuwrder`
- **`ktx hook` saves the original, then compresses, in one process.** If it fails,
  the agent gets its normal output. The compressed ID never reaches the agent.
  2026-07-01, firm, `gspugoqrpd`
- **The recovery footer is one line with `ktx read <id>`, and is off by default.**
  Its bytes count when ktx checks that the result is smaller. An earlier labeled
  block was seen by agents but not acted on. 2026-07-09, firm, `webxizwuci`
  `trweldzpke`
- **`ktx read` prints the original text, and `ktx get` prints the record.** A shell
  call that is only a recovery command is never compressed; a pipe or command list
  around one is. Agents only ever wanted the text. 2026-10-27, firm, `hsgbnahzew`
- **Record recovery attempts on every hook runtime, and show their cost next to
  savings.** Not built yet; see `TODO.md`. 2026-10-27, firm, `hsgbnahzew`
- **Plugins are `[[plugin]]` blocks in `ktx.toml`**, edited with `ktx plugin`. A
  plugin with a built-in's name replaces it. 2026-07-01, firm, `tllhidapad`
- **Routes use call metadata, not output content.** Every field in a rule must
  match and the first match wins. Content shape did not prove which profile helps.
  2026-07-25, firm, `luqmguqnom`
- **`command_regex` matches command text as written.** ktx does not parse shell
  quoting or nesting, because a wrong parse is hard to explain. 2026-12-28, firm,
  `jjqlvflecm`
- **Warn about truncation before `json-block`, but do not block it.** Verified
  text extraction by `unwrap-result` may change the format, and inner JSON stays
  protected. No general stage metadata or automatic ordering. Not built yet.
  2026-09-13, provisional, `hhdcvandfi`
- **Recipes are local files with only a stage list, expanded in place.** No
  nesting, remote loading, deduplication, or plugin definitions. Not built yet.
  2026-09-13, provisional, `alxohifdvh`
- **Do not normalize instructions or tool schemas.** The tested trim failed its
  quality and cost gates, and the runtime owns schema order. 2026-09-30, firm,
  `wyhmfqkjtz`

## Runtimes and plugins

- **One plugin per runtime, in this repository, installed by the runtime's own
  plugin system.** It finds ktx on `PATH`. Where the runtime runs plugin code, the
  statistics display turns off below a minimum ktx release. Generated copies
  drifted. 2026-10-22, firm, `tbllywdtbf` `rjnmbxjobr`
- **ktx edits only its own plugin entry in OpenCode's config**, and only for what
  OpenCode's command cannot do: uninstalling, switching source, and adding a
  project or checkout folder. It changes Claude Code only through the `claude`
  CLI. 2026-12-28, firm, `fcocelpllj` `kxazmkhnlj`
- **Plugin and binary come from the same source.** A release installs the package
  pinned to its version. A build without a release keeps a checkout entry, and
  otherwise installs the unpinned package. `mage install` changes Codex and
  OpenCode only where ktx is already set up. 2026-10-24, firm, `yvklyasskb`
  `yyorkhqcyb`
- **OpenCode 2.5.1 and later 2.x only.** Package 0.2.0 is the last for OpenCode 1.
  Each step stores the version that produced it. 2026-12-28, firm, `kxazmkhnlj`
- **Under `ktx run`, the wrapper owns the evidence.** Hooks stay quiet unless
  collection asks for them, and OpenCode 2 starts with `--standalone`. 2026-12-28,
  firm, `pidpeodiyn` `kxazmkhnlj`
- **Claude Code support covers `Bash` output.** ktx replaces only stdout, sets no
  timeout, and never exits 2. Other tools wait until their output round-trips
  exactly. 2026-10-22, firm, `cavzdptazv`
- **No executable hash checks at startup or in hooks.** A hash does not protect the
  database. Checksums belong where a file is downloaded. 2026-08-26, firm,
  `algmjykxaq`
- **The plugin frees an event's payload once ktx accepts it.** Identity stays in
  memory until the plugin restarts, so late events still match. 2026-09-07, firm,
  `rholpeffdq`

## Database safety

- **Older databases upgrade by themselves**, including for queries and `doctor`.
  After that, queries are read-only and never create a database. 2026-08-23, firm,
  `yzacopwwpm` `iklzthoapi`
- **A newer database is refused before any write.** Recover by upgrading ktx, never
  by lowering the version. 2026-07-27, firm, `iklzthoapi`
- **ktx owns every deadline.** Adapters wait for its result and add no timer, so
  one failure has one name. 2026-08-23, firm, `yzacopwwpm`
- **Schema releases must pass measured limits**, listed in
  [schema readiness](reference/schema-readiness.md#readiness-release-budget).
  2026-08-24, firm, `yzacopwwpm`
- **Development and tests never touch the live database.** 2026-07-27, firm,
  `iklzthoapi`
- **`doctor` reports file sizes and changes nothing.** No automatic cleanup. A
  future cleanup must prove that no evidence or recovery depends on what it
  deletes. 2026-09-13, firm, `davnqzeaps`

## Telemetry, cost, and statistics

- **Telemetry comes only from the agent runtime.** Provider docs and price lists
  are references, never evidence. 2026-07-24, firm, `uilebafxdn`
- **No claims about provider internals**: requests, cache hits or misses,
  evictions, eligibility, or prefixes. Runtime token counts cannot prove them.
  2026-07-26, firm, `ufrltsdlaw` `zcdzpzguri`
- **Hash context only from exact, sanitized bytes.** Do not hash secrets or
  general user text, and do not widen this before the
  [trust and redaction question](../ARCHITECTURE.md#trust-redaction-and-audit) is
  settled. 2026-07-26, firm, `ufrltsdlaw`
- **Reported cost and estimated API cost are separate fields.** Estimates use
  models.dev prices and need complete token counts. Experiments keep the exact
  price record. 2026-07-15, firm, `tjpgeboggp`
- **Use complete reported cost first, then a labeled estimate.** Both sides use the
  same basis. Uniformly zero reported cost, as on a subscription, falls back to the
  estimate. Unknown cost is never zero. 2026-09-30, firm, `qwyjhhjxhg`
- **Prompt cache hit rate is weighted by tokens**:
  `cache_read / (uncached_input + cache_read + cache_write)`. `ktx stats summary`
  pools every accepted step, across models and supported OpenCode versions.
  2026-12-28, firm, `ksfsxbvbkq` `kxazmkhnlj`
- **Savings cover only output whose delivery ktx knows.** Calls that Claude Code
  replaced with its own preview are counted apart. 2026-12-26, firm, `auospvpoaf`
- **`ktx stats refetch` estimates how much cut text agents fetched again.** It
  matches lines, stores nothing, and labels its figures as estimates. 2026-12-28,
  firm, `mzkqhrvetd`

## Benchmarks

- **ktx benchmarks itself, and is not a general agent evaluation harness.** An
  external evaluator may use its evidence, but owns its own setup and login.
  2026-08-02, firm, `pfplycywjz`
- **Count each measurement once, from its source.** Summaries and roll-ups are
  views, never inputs. Do not add up savings from different kinds of evidence, or
  call a correlation a cause. 2026-07-25, firm, `knzmjhynxa` `tdffoqjkxp`
- **Cost per correct answer**, so a cheap wrong answer cannot win. Exact-match
  scoring needs no model as judge. 2026-06-20, `sajbibepoa`
- **Describe samples; do not remove outliers.** Runs pair by cycle, and fewer than
  five pairs is exploratory. Only the cache comparison uses an interval, and only
  with five or more pairs. 2026-07-15, firm, `hmsncavikm` `ksfsxbvbkq`
- **Keep cold and warm-up runs out of the results.** Claim cache isolation only
  where the runtime supports it. 2026-07-15, firm, `ghpoujuxci`
- **Judge a pipeline by cost at equal quality**, not by hit rate alone.
  2026-08-09, firm, `ksfsxbvbkq`
- **Recovery-aware comparisons use runtime tokens per correct task.** That includes
  the cost of fetching text again. Screen offline before paid runs. 2026-08-26,
  firm, `xaojahwvyp`
- **Specs, tasks, and pipelines have names, not versions or paths.** Archives live
  in `.ktx/experiments/<id>` and keep exact input bytes and hashes. Old formats get
  no compatibility readers. 2026-08-28, firm, `wajoflwpoe`
- **Benchmarks run one pinned OpenCode version**, now 2.6.7. ktx and the plugin
  come from one commit, recorded in the archive. 2027-01-02, firm, `tbllywdtbf`
- **Recordings keep the raw stream.** Replay checks the parser and the costs
  against it. A partial recording never counts as complete, and ktx never deletes
  the last copy. 2026-09-06, firm, `kaassitjyj` `zyeasphydk`
- **Recording uses bounded memory and a private temporary file.** Output above
  SQLite's size limit is still scored, but not stored. 2026-09-06, firm,
  `jyykravpup` `zyeasphydk`
- **Docker inspection and capability replies are limited to 64 KiB.** 2026-09-05,
  firm, `bjqvkvgenm`
- **Live validation accepts only the exact evidence matrix** it was built for.
  2026-09-07, firm, `faoenlxbos`
- **`ktx optimize` changes only `pipeline.default.stages`.** Other routes stay as
  they are, and it stops if a test call reaches one. 2026-10-19, provisional,
  `curwztcion`
- **`ktx optimize --live` needs no checkout.** It compares the image with the
  running binary: the same release, or the same commit for a local build. It
  refuses a binary built from modified source. 2026-12-28, firm, `qhvtzmwrka`

## Replaced

| Old choice                                                     | Now                                                | IDs                                                 |
| -------------------------------------------------------------- | -------------------------------------------------- | --------------------------------------------------- |
| Route by detected content type; a separate memory pipeline     | Routes use call metadata                           | part of `juxcewxpkq`                                |
| `ktx read` prints the record as JSON                           | It prints the original text                        | part of `pccbsvboje` `qtxfuncnsf`                   |
| Live benchmarks run in openeval                                | ktx runs its own; offline replay stayed            | `vwkbbycmgx`                                        |
| One-time wrapper validation, and two argument fixes it found   | Done                                               | `bmuxqvwnup` `ytkmbadkce` `ssbteemqux` `lvuuqynajv` |
| First cache telemetry format, with conditional summary schemas | Current schemas; absent is still not zero          | `ymghvfzdck`                                        |
| A caller passes the executable's hash to open the database     | No hash checks                                     | `pkncauwnqe`, number 32                             |
| Queries fail on an older schema until the user migrates        | Automatic upgrade                                  | part of number 32                                   |
| Checks in a generated OpenCode plugin                          | An installed plugin package                        | number 33                                           |
| Login and model for the SkillsBench bridge                     | The bridge is removed                              | numbers 34 and 35                                   |
| Hit rate pooled only across OpenCode 1.18.5 steps              | All supported versions                             | number 36                                           |
| Benchmarks pinned to OpenCode 1.18.5                           | OpenCode 2.6.7                                     | `nvpafqfizc`, part of `kxazmkhnlj`                  |
| Keep old reports, campaigns, and evidence in the tree          | Removed on 2027-01-02; they are in git at `v0.3.0` | part of `wajoflwpoe` `pfplycywjz` `faoenlxbos`      |
| Working permissions for the September 2026 cleanup             | That work is finished                              | `yohiahsqjv`                                        |

Full records, with the alternatives considered, are in git up to commit
`4e606c5`:

```bash
git grep -l <id> 4e606c5
git show 4e606c5:<path>
```
