// `ktx read` — the I/O command that prints a stored tool call's original
// output. It is the command the recovery footer names, so it prints text an
// agent can use directly: the stored bytes, with no JSON wrapping and no added
// newline.
//
// An ID that belongs to a session has no output to print; it is a usage error
// that names `ktx get`, which prints records of either kind.
package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"

	dbpkg "github.com/jgabor/ktx/internal/db"
)

// runReadWith executes `ktx read` with injected output streams.
// stdout/stderr are injected so the read flow can be exercised without
// touching os.Stdout. The body opens the database, delegates to
// readLogic for the actual work, and translates the returned error
// into an exit-code + stderr envelope.
func runReadWith(args []string, opts Options, stdout, stderr io.Writer) int {
	target, err := dbpkg.ResolveTarget("")
	if err != nil {
		printError(stderr, internalError("ktx read: resolve database path: %v", err), opts.Format)
		return ExitInternal
	}
	db, err := openQueryDatabase(target, "read")
	if err != nil {
		printError(stderr, err, opts.Format)
		return exitCodeOf(err)
	}
	defer func() {
		if db != nil {
			_ = db.Close()
		}
	}()

	_, err = readLogic(args, &db, stdout)
	if err != nil {
		printError(stderr, err, opts.Format)
		return exitCodeOf(err)
	}
	return ExitOK
}

// readLogic reads one tool call from an open database and writes its output.
//
// Step-by-step:
//  1. Parse --help/-h.
//  2. If --help, render printReadHelp and return.
//  3. Validate exactly one positional (the ID).
//  4. db.GetRecord(id): tool_calls first, then sessions.
//  5. Close the retrieved record's database handle and clear db.
//  6. Reject a session; write a tool call's output verbatim to stdout.
//
// Anything that fails becomes a typed *Error (usage / not-found /
// internal) so the caller can map it to the right exit code.
func readLogic(args []string, db **dbpkg.DB, stdout io.Writer) (any, error) {
	var showHelp bool
	fs := flag.NewFlagSet("ktx read", flag.ContinueOnError)
	fs.SetOutput(io.Discard) // we render our own errors and help
	fs.BoolVar(&showHelp, "help", false, "show help")
	fs.BoolVar(&showHelp, "h", false, "show help (shorthand)")

	if err := fs.Parse(args); err != nil {
		// The dispatcher removes --format before invoking this function;
		// direct callers receive normal unknown-flag validation.
		return nil, usageError("ktx read: %v", err)
	}
	if showHelp {
		printReadHelp(stdout)
		return nil, nil
	}

	rest := fs.Args()
	if len(rest) == 0 {
		return nil, usageError("ktx read: missing required argument: <id>")
	}
	if len(rest) > 1 {
		return nil, usageError("ktx read: unexpected argument %q; ktx read takes a single ID", rest[1])
	}
	id := rest[0]

	record, err := (*db).GetRecord(id)
	if err != nil {
		if errors.Is(err, dbpkg.ErrNotFound) {
			return nil, missingIDError("ktx read", *db, id, "tool call")
		}
		return nil, internalError("ktx read: get record: %v", err)
	}

	call, ok := record.(*dbpkg.ToolCall)
	if !ok {
		return nil, missingIDError("ktx read", *db, id, "tool call")
	}

	// GetRecord has copied the row into Go-owned values. Release the
	// read-only handle before stdout can block on a large record.
	database := *db
	*db = nil
	_ = database.Close()

	if _, err := io.WriteString(stdout, call.Output); err != nil {
		return nil, internalError("ktx read: write output: %v", err)
	}
	return nil, nil
}

// readCommandFunc is the dispatch wrapper. The dispatcher already
// opened the DB read-only and parsed --help/--format; the verb
// receives a *DispatchContext carrying the populated DB and a clean
// positional Args tail. The verb's only responsibility is to apply
// readLogic and surface the typed error to the dispatcher's
// printError + exitCodeOf pipeline.
func readCommandFunc(ctx *DispatchContext) (any, error) {
	return readLogic(ctx.Args, &ctx.DB, ctx.Stdout)
}

// init registers `ktx read` with the dispatch module. After init
// runs, the verb is reachable through runWith.
func init() {
	Register("read", RegisterOptions{
		Description:       "print a tool call's original output by ID",
		DatabaseAccess:    DatabaseReadOnly,
		PassthroughStdout: true,
		Help:              printReadHelp,
	}, readCommandFunc)
}

// printReadHelp writes the `ktx read` help. Mirrors `ktx write --help`
// style so the two I/O primitives present consistently. Used both as
// the dispatcher's Help hook (renderHelp invokes it on --help) and
// from readLogic when runReadWith is invoked directly with --help.
func printReadHelp(w io.Writer) {
	fmt.Fprintln(w, "ktx read — print a tool call's original output")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Usage: ktx read <tool-call-id>")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Prints the stored original output of a tool call, addressed by its 16-char")
	fmt.Fprintln(w, "nanoid ID. This is the command the recovery footer names; run it on its own")
	fmt.Fprintln(w, "and `ktx hook` never compresses the result.")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Exit codes:")
	fmt.Fprintln(w, "  0  output printed (an empty output prints nothing)")
	fmt.Fprintln(w, "  1  usage error (missing/invalid argument, unknown flag, an ID that names")
	fmt.Fprintln(w, "     something else; the error says what it is and which command takes it)")
	fmt.Fprintln(w, "  2  record not found")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Output: the original bytes, verbatim. No JSON wrapping, no added newline, and")
	fmt.Fprintln(w, "no --format flag.")
	fmt.Fprintln(w, "Database path: KTX_DB env or $XDG_DATA_HOME/ktx/ktx.db (see 'ktx db path').")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Related commands:")
	fmt.Fprintln(w, "  ktx get         print the whole record of a tool call or session (JSON default)")
	fmt.Fprintln(w, "  ktx decompress  print the original output behind a compressed ID")
	fmt.Fprintln(w, "  ktx write       persist a tool_call record from sidecar input")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Run 'ktx --help' for the top-level command list.")
}
