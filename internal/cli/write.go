// `ktx write` — the I/O command that persists a tool_call record to the
// database. It reads a flat JSON tool_call from stdin, resolves the
// session identity (caller-provided or ppid-based), and persists the
// record. Output is the persisted record ID as raw JSON on stdout — no
// --format flag (I/O primitive).
//
// Two payload shapes share one command via event_type:
//   - tool_call (default): a full flat tool_call record.
//   - session_close: just session_id + timestamp; sets ended_at on the
//     session row (sidecar close path).
//
// Session resolution when session_id is absent: ppid file lookup at
// $XDG_RUNTIME_DIR/ktx/sessions/<ppid>.json, with liveness + PID-reuse
// guards. The resolution logic lives in the db package package; this file
// owns the I/O (stdin, stdout, errors, dispatch).
//
// The command reads stdin and writes raw JSON; the dispatcher supplies its
// database and streams.
package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"

	dbpkg "github.com/jgabor/ktx/internal/db"
)

// runWriteWith executes `ktx write` with injected input and output streams.
// stdin/stdout/stderr are injected so the write flow can be exercised
// without touching os.Stdin or os.Stdout. The body opens the database,
// delegates to writeLogic for the actual work, and translates the
// returned error into an exit-code + stderr envelope.
func runWriteWith(args []string, opts Options, stdin io.Reader, stdout, stderr io.Writer) int {
	target, err := dbpkg.ResolveTarget("")
	if err != nil {
		printError(stderr, internalError("ktx write: resolve database path: %v", err), opts.Format)
		return ExitInternal
	}
	db, err := openDatabase(target, "write")
	if err != nil {
		printError(stderr, err, opts.Format)
		return exitCodeOf(err)
	}
	defer db.Close()

	_, err = writeLogic(args, stdin, db, stdout)
	if err != nil {
		printError(stderr, err, opts.Format)
		return exitCodeOf(err)
	}
	return ExitOK
}

// writeLogic validates and persists one stdin payload using an open database.
//
// Step-by-step:
//  1. Parse --help/-h.
//  2. If --help, render printWriteHelp and return.
//  3. Reject trailing positionals (input is read from stdin).
//  4. Read stdin body; reject empty body and malformed JSON.
//  5. Dispatch on event_type: tool_call or session_close.
func writeLogic(args []string, stdin io.Reader, db *dbpkg.DB, stdout io.Writer) (any, error) {
	var showHelp bool
	fs := flag.NewFlagSet("ktx write", flag.ContinueOnError)
	fs.SetOutput(io.Discard) // we render our own errors and help
	fs.BoolVar(&showHelp, "help", false, "show help")
	fs.BoolVar(&showHelp, "h", false, "show help (shorthand)")

	if err := fs.Parse(args); err != nil {
		return nil, usageError("ktx write: %v", err)
	}
	if showHelp {
		printWriteHelp(stdout)
		return nil, nil
	}
	if len(fs.Args()) > 0 {
		return nil, usageError("ktx write: unexpected argument %q; input is read from stdin", fs.Arg(0))
	}

	body, err := io.ReadAll(stdin)
	if err != nil {
		return nil, internalError("ktx write: read stdin: %v", err)
	}
	if len(body) == 0 {
		return nil, usageError("ktx write: no input on stdin")
	}

	var tc dbpkg.ToolCall
	if err := json.Unmarshal(body, &tc); err != nil {
		return nil, usageError("ktx write: parse JSON: %v", err)
	}

	eventType := tc.EventType
	if eventType == "" {
		eventType = "tool_call"
	}

	switch eventType {
	case "tool_call":
		return writeToolCallLogic(&tc, db, stdout)
	case "session_close":
		return writeCloseLogic(&tc, db, stdout)
	default:
		return nil, usageError("ktx write: unknown event_type %q (want %q or %q)", eventType, "tool_call", "session_close")
	}
}

// writeToolCallLogic validates the required fields (id, tool,
// timestamp), resolves the session id, fills in the content hash if
// missing, and persists the record via db.PersistToolCall. The record
// ID (tc.ID) is printed as raw JSON.
func writeToolCallLogic(tc *dbpkg.ToolCall, db *dbpkg.DB, stdout io.Writer) (any, error) {
	producer := dbpkg.ProducerWrite
	tc.Producer = &producer

	// Required structural fields. id, tool, and timestamp are
	// meaningless if empty; input, output, and content_hash are accepted as
	// supplied (including empty strings, e.g. a tool with no output).
	if tc.ID == "" {
		return nil, usageError("ktx write: missing required field: id")
	}
	if !dbpkg.IDPattern.MatchString(tc.ID) {
		return nil, usageError("ktx write: invalid id %q: want 16 lowercase letters (a-z)", tc.ID)
	}
	if tc.Tool == "" {
		return nil, usageError("ktx write: missing required field: tool")
	}
	if tc.Timestamp == "" {
		return nil, usageError("ktx write: missing required field: timestamp")
	}

	// Resolve session id: caller-provided (sidecar) or ppid-based (adapter).
	sessionID, err := db.ResolveSessionID(tc.SessionID, tc.Timestamp)
	if err != nil {
		if errors.Is(err, dbpkg.ErrNotFound) {
			return nil, notFoundError("ktx write: session %q not found", tc.SessionID)
		}
		return nil, internalError("ktx write: resolve session: %v", err)
	}
	tc.SessionID = sessionID

	if tc.ContentHash == "" && tc.Output != "" {
		tc.ContentHash = dbpkg.ContentHash(tc.Output)
	}

	if err := db.PersistToolCall(tc); err != nil {
		if errors.Is(err, dbpkg.ErrToolCallConflict) {
			return nil, conflictError("ktx write: id %q is already stored; run `ktx get %s` to inspect it", tc.ID, tc.ID)
		}
		return nil, internalError("ktx write: persist tool_call: %v", err)
	}

	return nil, acknowledgeWriteID(stdout, tc.ID)
}

// writeCloseLogic handles the session_close payload:
// sets ended_at on the session row via db.CloseSession. The
// session_id is printed as raw JSON so the caller can confirm which
// session was closed.
func writeCloseLogic(tc *dbpkg.ToolCall, db *dbpkg.DB, stdout io.Writer) (any, error) {
	if tc.SessionID == "" {
		return nil, usageError("ktx write: session_close requires session_id")
	}
	if tc.Timestamp == "" {
		return nil, usageError("ktx write: session_close requires timestamp")
	}

	if err := db.CloseSession(tc.SessionID, tc.Timestamp); err != nil {
		if errors.Is(err, dbpkg.ErrNotFound) {
			return nil, notFoundError("ktx write: session %q not found", tc.SessionID)
		}
		return nil, internalError("ktx write: close session: %v", err)
	}

	return nil, acknowledgeWriteID(stdout, tc.SessionID)
}

// writeCommandFunc is the dispatch wrapper. The dispatcher already
// opened the DB with write access, exposed os.Stdin via ctx.Stdin
// (NeedsStdin=true), and parsed --help/--format. The verb receives a
// *DispatchContext carrying the populated DB, stdin, and a clean
// positional Args tail. The verb's only responsibility is to apply
// writeLogic and surface the typed error to the dispatcher's
// printError + exitCodeOf pipeline.
func writeCommandFunc(ctx *DispatchContext) (any, error) {
	return writeLogic(ctx.Args, ctx.Stdin, ctx.DB, ctx.Stdout)
}

// init registers `ktx write` with the dispatch module. After init
// runs, the verb is reachable through runWith.
func init() {
	Register("write", RegisterOptions{
		Description:       "persist a tool_call record from sidecar input",
		DatabaseAccess:    DatabaseReadWrite,
		NeedsStdin:        true,
		PassthroughStdout: true,
		Help:              printWriteHelp,
	}, writeCommandFunc)
}

// printID writes a raw JSON ID for compression output, independent of --format.
func printID(w io.Writer, id string) {
	_ = json.NewEncoder(w).Encode(id)
}

// acknowledgeWriteID reports delivery failure without undoing committed evidence.
func acknowledgeWriteID(w io.Writer, id string) error {
	data, err := json.Marshal(id)
	if err == nil {
		data = append(data, '\n')
		var n int
		n, err = w.Write(data)
		if err == nil && n != len(data) {
			err = io.ErrShortWrite
		}
	}
	if err != nil {
		return internalError("ktx write: evidence %q committed; acknowledgement delivery failed: %v; inspect the committed identity before retrying; do not resubmit with a new ID", id, err)
	}
	return nil
}

// printWriteHelp writes the `ktx write` help. Used both as the
// dispatcher's Help hook (renderHelp invokes it on --help) and from
// writeLogic when runWriteWith is invoked directly with --help.
func printWriteHelp(w io.Writer) {
	fmt.Fprintln(w, "ktx write — persist a tool_call record from sidecar input")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Usage: ktx write < stdin")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Reads a flat JSON tool_call from stdin and persists it to the database.")
	fmt.Fprintln(w, "Prints the persisted record ID as raw JSON to stdout.")
	fmt.Fprintln(w, "If acknowledgement delivery fails, exits 4 with the committed ID on stderr.")
	fmt.Fprintln(w, "Evidence is not rolled back; inspect that identity before retrying, never submit a new ID.")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Input fields:")
	fmt.Fprintln(w, "  Required:")
	fmt.Fprintln(w, "    id            record ID (16 lowercase letters, a-z)")
	fmt.Fprintln(w, "    tool          tool name")
	fmt.Fprintln(w, "    timestamp     event timestamp (caller-supplied string)")
	fmt.Fprintln(w, "  Optional:")
	fmt.Fprintln(w, "    session_id, input, output, content_hash")
	fmt.Fprintln(w, "    tokens_in, tokens_out, cost, latency_ms, model, provider, runtime")
	fmt.Fprintln(w, "    exit_code     diagnostic only after persistence")
	fmt.Fprintln(w, "    is_error      explicit caller assertion: false=success, true=failure")
	fmt.Fprintln(w, "    event_type    \"tool_call\" (default) or \"session_close\"")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Missing is_error is unknown. Non-boolean is_error is malformed and rejected")
	fmt.Fprintln(w, "before persistence. Runtime, model, and provider labels do not strengthen")
	fmt.Fprintln(w, "the assertion's authority. Supply only metadata whose authority the sidecar")
	fmt.Fprintln(w, "caller establishes.")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "When session_id is absent, ktx resolves the session by ppid file lookup")
	fmt.Fprintln(w, "at $XDG_RUNTIME_DIR/ktx/sessions/<ppid>.json and reuses it if the parent")
	fmt.Fprintln(w, "process is alive and the start-time matches; otherwise it closes the old")
	fmt.Fprintln(w, "session and opens a new one.")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Exit codes:")
	fmt.Fprintln(w, "  0  record stored; id printed")
	fmt.Fprintln(w, "  1  usage error (missing or invalid field, malformed JSON)")
	fmt.Fprintln(w, "  2  session_id not found")
	fmt.Fprintln(w, "  3  id already stored; the first record is unchanged")
	fmt.Fprintln(w, "  4  internal error, or the id could not be delivered after the commit")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Output: raw JSON (the record ID). No --format flag.")
	fmt.Fprintln(w, "Database path: KTX_DB env or $XDG_DATA_HOME/ktx/ktx.db (see 'ktx db path').")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Run 'ktx --help' for the top-level command list.")
}
