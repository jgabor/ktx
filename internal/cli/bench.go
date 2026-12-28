// `ktx bench` — the benchmark namespace.
//
// bench owns the headline number that proves or disputes the cost
// contract. The public surface includes run, report, export, compare, rank,
// validate, agent, and corpus command families. The original
// database-backed commands are:
//
//	ktx bench run <agent> <model> <task>
//	    Consumes the methodology, runs the agent via the existing
//	    wrapper path (ktx run <agent> ...), scores per the methodology's
//	    scoring function (v1 = exact_match), persists a bench_runs row
//	    with cost derived at write time, and prints the headline
//	    number to stdout plus a one-line summary to stderr (wrapper
//	    convention).
//
//	ktx bench report [<id>] [--methodology <ver>]
//	    Reads the bench_runs table and emits the headline number with
//	    the methodology reference visible (JSON default + --format text).
//	    Three invocation modes: list (no <id>, all rows in insertion order);
//	    single-row (<id>, emits the row directly, not-found → exit 2);
//	    filtered (--methodology <ver>, recomputes headline on the
//	    filtered set).
//
// Database path resolution: KTX_DB env > default. The dispatch is the
// same shape as `ktx prices` and `ktx doctor` — a namespace with
// subcommands, no flags of its own (v1).
//
// Supported native methodology source files are explicitly embedded from
// `tools/bench`, so the installed binary does not depend on a source checkout.
// Each source definition is the reproducibility contract for its benchmark.
//
// Output contract: JSON default with --format text for humans.
// The headline number is `cost_per_correct = cost_USD / max(score,
// 1e-9)` USD, six decimal places. The JSON envelope carries the
// headline, the rows array (one element for the just-inserted row in
// `bench run`, all rows for `bench report`), and the methodology
// version string for offline reproduction.
package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/jgabor/ktx/internal/benchregistry"
)

// benchEpsilon is the division-by-zero guard from the methodology
// formula (`cost_per_correct = cost_USD / max(score, 1.0e-9)`).
// score=0 produces a very large cost-per-correct value.
const benchEpsilon = 1.0e-9

// runBenchWith is the testable core of `ktx bench`.
// stdout/stderr are injected so the namespace dispatch flow can be
// exercised without touching os.Stdout/Stderr. The body parses the
// top-level bench flag set and dispatches to runBenchReport or
// runBenchRun, returning the sub-handler's exit code directly.
func runBenchWith(args []string, opts Options, stdout, stderr io.Writer) int {
	return runDispatchWithOptions("bench", args, opts, stdout, stderr)
}

// benchCommandFunc routes the bench namespace to its subcommands.
// Subcommands render their own diagnostics and return their status through
// benchSubToExit.
func benchCommandFunc(ctx *DispatchContext) (any, error) {
	if len(ctx.Args) == 1 && (ctx.Args[0] == "--help" || ctx.Args[0] == "-h") {
		printBenchHelp(ctx.Stdout)
		return nil, nil
	}
	if len(ctx.Args) == 0 {
		printBenchHelp(ctx.Stdout)
		return nil, nil
	}

	sub := ctx.Args[0]
	tail := ctx.Args[1:]
	if sub == "rank" && (strings.Join(tail, " ") == "--current-cost --help" || strings.Join(tail, " ") == "--help --current-cost" || strings.Join(tail, " ") == "--current-cost -h" || strings.Join(tail, " ") == "-h --current-cost") {
		printBenchSubcommandHelp(ctx.Stdout, sub)
		return nil, nil
	}
	if len(tail) == 1 && (tail[0] == "--help" || tail[0] == "-h") {
		if printBenchSubcommandHelp(ctx.Stdout, sub) {
			return nil, nil
		}
	}
	opts := Options{Format: ctx.Format}

	switch sub {
	case "run":
		return benchSubToExit(runBenchRun(tail, opts, ctx.Stdout, ctx.Stderr))
	case "report":
		return benchSubToExit(runBenchReport(tail, opts, ctx.Stdout, ctx.Stderr))
	case "export":
		return benchSubToExit(runBenchExport(tail, opts, ctx.Stdout, ctx.Stderr))
	case "compare":
		return benchSubToExit(runBenchCompare(tail, opts, ctx.Stdout, ctx.Stderr))
	case "screen":
		return benchSubToExit(runBenchScreen(tail, opts, ctx.Stdout, ctx.Stderr))
	case "rank":
		return benchSubToExit(runBenchRank(tail, opts, ctx.Stdout, ctx.Stderr))
	case "list":
		return benchSubToExit(runBenchList(tail, opts, ctx.Stdout, ctx.Stderr))
	case "show":
		return benchSubToExit(runBenchShow(tail, opts, ctx.Stdout, ctx.Stderr))
	case "summarize":
		return benchSubToExit(runBenchSummarize(tail, opts, ctx.Stdout, ctx.Stderr))
	case "validate":
		return benchSubToExit(runBenchValidate(tail, opts, ctx.Stdout, ctx.Stderr))
	case "corpus":
		return benchSubToExit(runBenchCorpus(tail, opts, ctx.Stdout, ctx.Stderr))
	case "agent":
		return benchSubToExit(runBenchAgent(tail, opts, ctx.Stdout, ctx.Stderr))
	default:
		return nil, usageError("ktx bench: unknown subcommand %q; run 'ktx bench --help'", sub)
	}
}

// benchSubToExit forwards a subcommand status without rendering a second error
// envelope; benchmark subcommands own their diagnostics.
func benchSubToExit(code int) (any, error) {
	if code == ExitOK {
		return nil, nil
	}
	return nil, exitWith(code)
}

// init registers `ktx bench`. Its subcommands open the database when needed.
func init() {
	Register("bench", RegisterOptions{
		Subcommands:   []string{"agent", "compare", "corpus", "export", "list", "rank", "report", "run", "screen", "show", "summarize", "validate"},
		Description:   "benchmark runs, experiments, and reports",
		FormatDefault: FormatJSON,
		Help:          printBenchHelp,
		HelpForArgs: func(args []string, w io.Writer) bool {
			return len(args) > 0 && printBenchSubcommandHelp(w, args[0])
		},
	}, benchCommandFunc)
}

// printBenchHelp writes the `ktx bench --help` text. Mirrors the
// help style of `ktx prices --help` and `ktx doctor --help`.
func printBenchHelp(w io.Writer) {
	fmt.Fprintln(w, "ktx bench — benchmark namespace")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Usage: ktx bench <subcommand> [args]")
	fmt.Fprintln(w)
	printOwnedArgumentHelp(w)
	fmt.Fprintln(w, "Subcommands:")
	fmt.Fprintln(w, "  run <agent> <model> <task> --spec <id>")
	fmt.Fprintln(w, "      Execute the spec-pinned (agent, model, task) triple,")
	fmt.Fprintln(w, "      persist a bench_runs row with the headline number, and print")
	fmt.Fprintln(w, "      the headline to stdout (JSON default) plus a one-line")
	fmt.Fprintln(w, "      summary to stderr.")
	fmt.Fprintln(w, "  run --replay <session-id>")
	fmt.Fprintln(w, "      Replay a database-recorded session: re-parse the JSONL stream,")
	fmt.Fprintln(w, "      re-aggregate usage/cost/cache, and emit a")
	fmt.Fprintln(w, "      consistency headline comparing replay-derived metrics to the")
	fmt.Fprintln(w, "      original bench_runs row when present. Parentless streams remain")
	fmt.Fprintln(w, "      supported with comparison unavailable. PASS and informational")
	fmt.Fprintln(w, "      usage/cost/cache DRIFT exit 0; integrity or parser FAIL exits 4.")
	fmt.Fprintln(w, "      Zero agent calls. A path-like value remains a session-id.")
	fmt.Fprintln(w, "  run --replay-file <path>")
	fmt.Fprintln(w, "      Strictly verify a portable fixture offline by explicit path. Version 1")
	fmt.Fprintln(w, "      requires a benchmark parent; stream content/format/SHA-256; parser count;")
	fmt.Fprintln(w, "      nullable usage, cost, and cache fields (absent differs from zero); and")
	fmt.Fprintln(w, "      controlled built-in compression expectations. Malformed contracts exit 1")
	fmt.Fprintln(w, "      with failure_class=invalid-replay-fixture and a correction. Expectation")
	fmt.Fprintln(w, "      drift emits evidence and exits 4 with")
	fmt.Fprintln(w, "      failure_class=replay-fixture-verification-failed. File replay never reads")
	fmt.Fprintln(w, "      the database, user configuration, or plugins.")
	fmt.Fprintln(w, "      The SHA-256 detects accidental content drift; it is not a defense")
	fmt.Fprintln(w, "      against a committer changing both content and expectations.")
	fmt.Fprintln(w, "  report [<id>] [--spec <id>] [--format text|json]")
	fmt.Fprintln(w, "      Emit the headline from persisted bench_runs rows.")
	fmt.Fprintln(w, "      Without <id>: list all rows in insertion order (oldest first);")
	fmt.Fprintln(w, "        headline is the spec-defined aggregate across rows.")
	fmt.Fprintln(w, "      With <id>: emit a single row by nanoid; not-found → exit 2.")
	fmt.Fprintln(w, "      Lists add cost_selection; --current-cost <id> adds a row envelope.")
	fmt.Fprintln(w, "      --spec filters rows by the registered spec's internal format version; the")
	fmt.Fprintln(w, "        headline is recomputed from the filtered set.")
	fmt.Fprintln(w, "  export [--output <path|->] <session-id>")
	fmt.Fprintln(w, "      Export one consistent benchmark-parented opencode-jsonl-1 stream as a")
	fmt.Fprintln(w, "      canonical version 1 fixture. Defaults to stdout; --output - is explicit")
	fmt.Fprintln(w, "      stdout delivery and file publication is atomic. The source database is")
	fmt.Fprintln(w, "      read-only. Unsupported source evidence exits 1 with")
	fmt.Fprintln(w, "      failure_class=invalid-replay-fixture-source; missing sessions exit 2.")
	fmt.Fprintln(w, "      Export validates consistency, not privacy or redaction; review raw stream")
	fmt.Fprintln(w, "      content before sharing. See docs/guides/pipelines.md for the refresh procedure.")
	fmt.Fprintln(w, "  compare --spec <id> --model <model> [--variant <name>] --task <id> [--baseline <id>] [--candidate <id>]")
	fmt.Fprintln(w, "      Run a retained live baseline/candidate experiment.")
	fmt.Fprintln(w, "      --preflight attests source/image collection capability without auth,")
	fmt.Fprintln(w, "      model calls, or experiment artifacts; normal comparisons run it too.")
	fmt.Fprintln(w, "      The generic preflight returns before task loading; --build adds image creation.")
	fmt.Fprintln(w, "      --pricing-snapshot <pricing.json> pins those exact bytes; --pricing-sha256")
	fmt.Fprintln(w, "      optionally requires their identity. Preflight validates the pin and model.")
	fmt.Fprintln(w, "      --runtime-config <file.json> retains one self-contained OpenCode model")
	fmt.Fprintln(w, "      registration and mounts the same bytes read-only for both arms; compare only.")
	fmt.Fprintln(w, "      --read-description-treatment read-three-bullets-v1 is a benchmark-only")
	fmt.Fprintln(w, "      OpenCode 1.18.5 hook treatment; requires identical passthrough arms, corpus")
	fmt.Fprintln(w, "      tasks, openai/gpt-6-luna/high, runtime-config, pinned pricing, observed")
	fmt.Fprintln(w, "      cache control, --target-valid 1 --max-attempts 2 and no warmup.")
	fmt.Fprintln(w, "      --first-arm baseline|candidate selects the actual first treatment arm without")
	fmt.Fprintln(w, "      relabeling; --estimated-cost-limit <USD> stops before the next attempt when")
	fmt.Fprintln(w, "      cumulative pinned-price estimates reach the limit or coverage is incomplete.")
	fmt.Fprintln(w, "      Both options require this two-attempt treatment and are compare-only, not rank.")
	fmt.Fprintln(w, "      The finite positive limit also requires --pricing-sha256. Failures retain")
	fmt.Fprintln(w, "      usage and execution-stop.json; a final attempt may overshoot (not a bill cap).")
	fmt.Fprintln(w, "      Retains hook and turn evidence; existing scores do not prove semantic preservation.")
	fmt.Fprintln(w, "      Cache-aware opt-in: --spec prompt-cache-token-hit-rate")
	fmt.Fprintln(w, "      with --cache-control auto|isolated|observed, --warmup N (default 1), --rounds N (default 5).")
	fmt.Fprintln(w, "      This current path emits summary schema 5 under cache-reuse-v2.")
	fmt.Fprintln(w, "      Claims about provider-internal behavior remain forbidden.")
	fmt.Fprintln(w, "  screen --population <path> --config <ktx.toml>... --anchor-config <ktx.toml>")
	fmt.Fprintln(w, "      Screen full configurations offline and emit bounded aggregate JSON.")
	fmt.Fprintln(w, "  rank --spec <id> --model <model> [--variant <name>] --task <id> [--baseline <id>] [--candidate <id>,...]")
	fmt.Fprintln(w, "      Compare and rank named pipeline configurations.")
	fmt.Fprintln(w, "  list")
	fmt.Fprintln(w, "      List experiments found under .ktx/experiments.")
	fmt.Fprintln(w, "  show [--current-cost] <id>")
	fmt.Fprintln(w, "      Show an experiment manifest by ID.")
	fmt.Fprintln(w, "      --current-cost loads a read-only retained-source cost view; default stays manifest-only.")
	fmt.Fprintln(w, "  rank --current-cost <campaign-id> [--format text|json]")
	fmt.Fprintln(w, "      Reads retained pairs for current ranking and acceptance; historical ranking stays unchanged.")
	fmt.Fprintln(w, "  validate <id>")
	fmt.Fprintln(w, "      Verify retained artifacts, hashes, links, and summary bytes.")
	fmt.Fprintln(w, "  summarize <id>")
	fmt.Fprintln(w, "      Regenerate an experiment summary by ID.")
	fmt.Fprintln(w, "  agent --capabilities")
	fmt.Fprintln(w, "      Emit the offline image collector contract as structured JSON.")
	fmt.Fprintln(w, "  corpus generate [--output <directory>]")
	fmt.Fprintln(w, "      Regenerate the deterministic planted-fact corpus.")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Benchmark specs and tasks are selected by registered semantic IDs. The")
	fmt.Fprintln(w, "CLI inputs (agent, model, task) must match the spec's")
	fmt.Fprintln(w, "pinned triple; a drift is a usage error so the headline matches")
	fmt.Fprintln(w, "the registered spec (reproducibility contract).")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Output format:")
	fmt.Fprintln(w, "  json (default)  {headline, methodology_version, rows} envelope")
	fmt.Fprintln(w, "                  (single-row <id> emits the row directly)")
	fmt.Fprintln(w, "  text            one-line headline + tabwriter-aligned rows")
	fmt.Fprintln(w, "                  (single-row <id> emits a key-value summary)")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Exit codes:")
	fmt.Fprintln(w, "  0  success; database replay DRIFT is informational")
	fmt.Fprintln(w, "  1  usage/contract error (wrong args, invalid format or fixture/source)")
	fmt.Fprintln(w, "     or a completed validate, compare, rank or preflight whose target was not met")
	fmt.Fprintln(w, "  2  not found (unknown spec, task, pipeline, experiment, campaign, report or")
	fmt.Fprintln(w, "     recorded session ID)")
	fmt.Fprintln(w, "  3  conflict (experiment or campaign ID already in use)")
	fmt.Fprintln(w, "  4  internal/verification failure (Docker, image, auth, database, output,")
	fmt.Fprintln(w, "     replay FAIL or fixture drift)")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Database path: KTX_DB env or $XDG_DATA_HOME/ktx/ktx.db (see 'ktx db path').")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Run 'ktx --help' for the top-level command list.")
}

func printBenchSubcommandHelp(w io.Writer, sub string) bool {
	type help struct{ usage, effect, next string }
	helpBySubcommand := map[string]help{
		"run":       {"ktx bench run <agent> <model> <task> --spec <id> | ktx bench run --replay <session-id> | ktx bench run --replay-file <path>", "Runs and persists a benchmark, replays a recorded session, or verifies a portable fixture.", "Next: ktx bench report --spec <id> for a new run."},
		"report":    {"ktx bench report [<id>] [--spec <id>] [--current-cost] [--format text|json]", "Reads persisted benchmark rows. Lists add current cost metadata; --current-cost wraps a single row without changing its fields.", "Next: use a row ID with ktx bench report <id>."},
		"export":    {"ktx bench export [--output <path|->] <session-id>", "Exports one recorded benchmark session as a portable fixture.", "Next: ktx bench run --replay-file <path>"},
		"compare":   {"ktx bench compare --spec <id> --model <model> --task <id> [--baseline <id>] [--candidate <id>]", "Runs a retained live baseline/candidate experiment. --preflight makes no model calls or experiment artifacts.", "Next: run --preflight first, then ktx bench validate <experiment-id>."},
		"screen":    {"ktx bench screen --population <path> --config <path>... --anchor-config <path>", "Screens complete pipeline configurations offline.", "Next: inspect the emitted shortlist and evidence."},
		"rank":      {"ktx bench rank --spec <id> --model <model> --task <id> [--baseline <id>] [--candidate <id>,...] | ktx bench rank --current-cost <campaign-id> [--format text|json]", "Runs retained comparisons with an additive current ranking, or reads a retained campaign without model calls or writes. Historical ranking fields remain unchanged.", "Next: ktx bench validate <experiment-id> for each result."},
		"list":      {"ktx bench list", "Lists experiment IDs from the fixed .ktx/experiments root.", "Next: ktx bench show <id>"},
		"show":      {"ktx bench show [--current-cost] <id>", "Reads one experiment manifest. --current-cost adds a retained-source view in a separate envelope without writing the archive.", "Next: ktx bench validate <id>"},
		"summarize": {"ktx bench summarize <id>", "Regenerates the derived summary for one experiment ID.", "Next: ktx bench validate <id>"},
		"validate":  {"ktx bench validate <id> [--format text|json]", "Verifies retained artifacts, hashes, links, and summary bytes.", "Next: fix reported evidence failures or retain the validated result."},
		"corpus":    {"ktx bench corpus generate [--output <directory>]", "Regenerates the deterministic benchmark corpus.", "Next: inspect the generated manifest."},
		"agent":     {"ktx bench agent --capabilities", "Reports offline benchmark collector capabilities.", "Next: use the report to verify benchmark-image eligibility."},
	}
	h, ok := helpBySubcommand[sub]
	if !ok {
		return false
	}
	fmt.Fprintf(w, "Usage: %s\n\n%s\n\n%s\n", h.usage, h.effect, h.next)
	if sub == "compare" {
		fmt.Fprintln(w, "\nTwo-attempt --read-description-treatment controls (see ktx bench --help):")
		fmt.Fprintln(w, "  --first-arm baseline|candidate  Actual first arm; labels and treatment stay fixed.")
		fmt.Fprintln(w, "  --estimated-cost-limit <USD>    Finite positive pinned-price stop threshold.")
		fmt.Fprintln(w, "Requires runtime-config, pricing-snapshot and pricing-sha256. Before each next")
		fmt.Fprintln(w, "attempt, incomplete usage/coverage or a reached limit stops execution, retaining")
		fmt.Fprintln(w, "execution-stop.json and all work. The last attempt may overshoot; not a bill cap.")
		fmt.Fprintln(w, "These options are compare-only, not rank. Omitted options preserve existing behavior.")
	}
	if sub == "compare" || sub == "rank" {
		if sub == "rank" {
			fmt.Fprintln(w, "\nOffline current-cost inspection:")
			fmt.Fprintln(w, "  ktx bench rank --current-cost <campaign-id> --format text")
			fmt.Fprintln(w, "Use this to apply current cost policy to a retained campaign ID, not an")
			fmt.Fprintln(w, "experiment ID. It makes no model calls, opens no database, and writes no archive.")
			fmt.Fprintln(w, "Requires retained source archives for every pair, not just summary.json.")
			fmt.Fprintln(w, "Current means policy, not today's prices: use complete valid reported cost")
			fmt.Fprintln(w, "first; if reports are missing or uniformly zero, use a whole-cohort API estimate")
			fmt.Fprintln(w, "on a common basis from retained usage and pricing snapshots. Otherwise costs")
			fmt.Fprintln(w, "are unavailable (NULL), with no cost winner. Historical fields stay unchanged;")
			fmt.Fprintln(w, "this view does not give an old campaign new methodological qualifications.")
		}
		registry := benchregistry.Active()
		fmt.Fprintln(w, "\nActive semantic IDs:")
		printBenchRegistryIDs(w, "spec", registry.Entries(benchregistry.Spec))
		printBenchRegistryIDs(w, "task", registry.Entries(benchregistry.Task))
		printBenchRegistryIDs(w, "baseline", registry.Entries(benchregistry.Pipeline))
		printBenchRegistryIDs(w, "candidate", registry.Entries(benchregistry.Pipeline))
		fmt.Fprintln(w, "\n--spec is required for live comparisons only. Selectors accept only these versionless semantic IDs.")
	}
	return true
}

func printBenchRegistryIDs(w io.Writer, label string, entries []benchregistry.Entry) {
	ids := make([]string, len(entries))
	for i, entry := range entries {
		ids[i] = entry.ID
	}
	fmt.Fprintf(w, "  %s: %s\n", label, strings.Join(ids, ", "))
}
