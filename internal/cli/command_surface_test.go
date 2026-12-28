package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	dbpkg "github.com/jgabor/ktx/internal/db"
)

const (
	surfaceCallID       = "surfacecallaaaaa"
	surfaceSessionID    = "surfacesessaaaaa"
	surfaceCompressedID = "surfacecompaaaaa"
	surfaceUnknownID    = "zzzzzzzzzzzzzzzz"
)

// How a command treats --format.
const (
	formatBoth   = "both"   // JSON and text
	formatJSON   = "json"   // a JSON document; text is rejected
	formatStored = "stored" // stored bytes or a protocol; no --format at all
	formatPlain  = "plain"  // a raw value on one line; no --format at all
	formatChild  = "child"  // arguments belong to the wrapped command
)

// surfaceCommand describes one command for the rules every command follows.
type surfaceCommand struct {
	args   []string // valid operands and required flags
	format string
	// operand completes args for commands whose ID is optional, so that one
	// more argument is one too many.
	operand []string
	// offline reports that the command can succeed here, so its output is
	// checked too. Others need an archive, an image or an agent.
	offline bool
	// unknown replaces args with IDs that do not exist, one form per entry.
	unknown [][]string
}

// commandSurface covers every registered command and subcommand. A command that
// is missing here fails TestCommandSurfaceCoversEveryCommand.
var commandSurface = map[string]surfaceCommand{
	"bench agent":     {args: []string{"--capabilities"}, format: formatBoth},
	"bench compare":   {args: []string{"--spec", "exact-match", "--model", "a/b", "--task", "crossfile-nav"}, format: formatBoth, unknown: [][]string{{"--spec", "unknown", "--model", "a/b", "--task", "crossfile-nav"}, {"--spec", "exact-match", "--model", "a/b", "--task", "unknown"}, {"--spec", "exact-match", "--model", "a/b", "--task", "crossfile-nav", "--candidate", "unknown"}, {"--preflight", "--spec", "unknown"}}},
	"bench corpus":    {args: []string{"generate", "--output", "corpus"}, format: formatBoth, offline: true},
	"bench export":    {args: []string{surfaceSessionID}, format: formatJSON, unknown: [][]string{{surfaceUnknownID}}},
	"bench list":      {format: formatBoth, offline: true},
	"bench rank":      {args: []string{"--current-cost", "campaign"}, format: formatBoth, unknown: [][]string{{"--current-cost", surfaceUnknownID}, {"--spec", "unknown", "--model", "a/b", "--task", "crossfile-nav"}, {"--spec", "exact-match", "--model", "a/b", "--task", "unknown"}, {"--spec", "exact-match", "--model", "a/b", "--task", "crossfile-nav", "--baseline", "unknown"}}},
	"bench report":    {format: formatBoth, offline: true, operand: []string{surfaceUnknownID}, unknown: [][]string{{surfaceUnknownID}, {"--spec", "unknown"}}},
	"bench run":       {args: []string{"--replay", surfaceSessionID}, format: formatBoth, unknown: [][]string{{"--replay", surfaceUnknownID}, {"opencode", "m", "t", "--spec", "unknown"}}},
	"bench screen":    {args: []string{"--population", "p", "--config", "c", "--anchor-config", "c"}, format: formatJSON},
	"bench show":      {args: []string{"experiment"}, format: formatJSON, unknown: [][]string{{surfaceUnknownID}}},
	"bench summarize": {args: []string{"experiment"}, format: formatBoth, unknown: [][]string{{surfaceUnknownID}}},
	"bench validate":  {args: []string{"experiment"}, format: formatBoth, unknown: [][]string{{surfaceUnknownID}}},

	"compress":   {args: []string{surfaceCallID}, format: formatStored, unknown: [][]string{{surfaceUnknownID}}},
	"decompress": {args: []string{surfaceCompressedID}, format: formatStored, unknown: [][]string{{surfaceUnknownID}}},
	"get":        {args: []string{surfaceCallID}, format: formatBoth, offline: true, unknown: [][]string{{surfaceUnknownID}}},
	"hook":       {format: formatStored},
	"list":       {format: formatBoth, offline: true},
	"read":       {args: []string{surfaceCallID}, format: formatStored, unknown: [][]string{{surfaceUnknownID}}},
	"write":      {format: formatStored},

	"config show": {format: formatBoth, offline: true},
	"doctor":      {format: formatBoth, offline: true},
	"init":        {args: []string{"claude"}, format: formatBoth, offline: true},
	"run":         {format: formatChild},

	"db migrate": {format: formatBoth, offline: true},
	"db path":    {format: formatPlain, offline: true},
	"db prune":   {format: formatPlain},
	"db report":  {format: formatJSON},

	"optimize":          {format: formatBoth, offline: true},
	"optimize apply":    {args: []string{strings.Repeat("0", 32)}, format: formatBoth, unknown: [][]string{{strings.Repeat("0", 32)}}},
	"optimize rollback": {args: []string{strings.Repeat("0", 32)}, format: formatBoth, unknown: [][]string{{strings.Repeat("0", 32)}}},
	"optimize show":     {args: []string{strings.Repeat("0", 32)}, format: formatBoth, unknown: [][]string{{strings.Repeat("0", 32)}}},

	"plugin add":    {args: []string{"surface", "/bin/cat"}, format: formatBoth, offline: true},
	"plugin list":   {format: formatBoth, offline: true},
	"plugin remove": {args: []string{"surface"}, format: formatBoth, unknown: [][]string{{"surface"}}},

	"prices path":   {format: formatPlain, offline: true},
	"prices update": {format: formatBoth, offline: true},

	"stats":                 {format: formatBoth, offline: true},
	"stats breakdown":       {format: formatBoth, offline: true},
	"stats live-validation": {args: []string{"--from", "2026-01-01T00:00:00Z", "--to", "2026-01-02T00:00:00Z", "--collection", surfaceSessionID, "--ingress", "run", "--candidate", "keep-ends:73:1"}, format: formatBoth},
	"stats summary":         {format: formatBoth, offline: true},
	"stats refetch":         {format: formatBoth, offline: true},

	"telemetry collector-open": {format: formatJSON},
	"telemetry cue-delivered":  {format: formatJSON},
	"telemetry event-record":   {format: formatJSON},
	"telemetry list":           {args: []string{"--session", surfaceSessionID}, format: formatBoth, offline: true, unknown: [][]string{{"--session", surfaceUnknownID}}},
	"telemetry record":         {format: formatJSON},
}

type surfaceTransport struct{ requests int }

func (s *surfaceTransport) RoundTrip(*http.Request) (*http.Response, error) {
	s.requests++
	body := `{"p":{"models":{"m":{"cost":{"input":1,"output":2}}}}}`
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

// surfaceRoot isolates one command: empty home and XDG folders, no agent on
// PATH, empty stdin, and a transport that counts requests.
func surfaceRoot(t *testing.T, seed bool) (root string, transport *surfaceTransport) {
	t.Helper()
	root = t.TempDir()
	for _, name := range []string{"HOME", "XDG_DATA_HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME", "XDG_RUNTIME_DIR"} {
		t.Setenv(name, filepath.Join(root, name))
	}
	t.Setenv("KTX_DB", "")
	t.Setenv("PATH", "")
	t.Chdir(root)

	stdin, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	previousStdin, previousTransport := os.Stdin, http.DefaultClient.Transport
	transport = &surfaceTransport{}
	os.Stdin, http.DefaultClient.Transport = stdin, transport
	t.Cleanup(func() {
		os.Stdin, http.DefaultClient.Transport = previousStdin, previousTransport
		_ = stdin.Close()
	})
	if !seed {
		return root, transport
	}
	path := filepath.Join(root, "XDG_DATA_HOME", "ktx", "ktx.db")
	d, err := dbpkg.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	seedToolCall(t, d, surfaceCallID, surfaceSessionID)
	if err := d.InsertCompressed(&dbpkg.Compressed{ID: surfaceCompressedID, SourceID: surfaceCallID, Output: "k", ContentHash: dbpkg.ContentHash("k"), Pipeline: "[]", Timestamp: "2026-06-18T12:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	return root, transport
}

func runSurface(args ...string) (code int, stdout, stderr string) {
	var out, diagnostic bytes.Buffer
	code = runWith(args, &out, &diagnostic)
	return code, out.String(), diagnostic.String()
}

func eachSurfaceCommand(t *testing.T, check func(t *testing.T, name []string, command surfaceCommand)) {
	t.Helper()
	for key, command := range commandSurface {
		t.Run(key, func(t *testing.T) { check(t, strings.Fields(key), command) })
	}
}

func TestCommandSurfaceCoversEveryCommand(t *testing.T) {
	var registered []string
	for verb, command := range dispatchRegistry {
		if command.opts.Subcommands == nil || command.opts.RunsBare {
			registered = append(registered, verb)
		}
		for _, sub := range command.opts.Subcommands {
			registered = append(registered, verb+" "+sub)
		}
	}
	for _, name := range registered {
		if _, ok := commandSurface[name]; !ok {
			t.Errorf("ktx %s is not in commandSurface; add it so the shared rules cover it", name)
		}
	}
	for name := range commandSurface {
		if !slices.Contains(registered, name) {
			t.Errorf("commandSurface lists ktx %s, which is not registered", name)
		}
	}
	for verb, command := range dispatchRegistry {
		if command.opts.Subcommands == nil {
			continue
		}
		surfaceRoot(t, false)
		if code, stdout, stderr := runSurface(verb, "surface-unknown"); code != ExitUsage || stdout != "" || !strings.Contains(stderr, "unknown subcommand") {
			t.Errorf("ktx %s surface-unknown: exit=%d stdout=%q stderr=%q", verb, code, stdout, stderr)
		}
	}
}

func TestCommandSurfaceHelpHasNoEffect(t *testing.T) {
	eachSurfaceCommand(t, func(t *testing.T, name []string, command surfaceCommand) {
		forms := [][]string{
			append(slices.Clone(name), "--help"),
			append(slices.Clone(name), "-h"),
			append([]string{name[0], "--help"}, name[1:]...),
		}
		if command.format != formatChild {
			forms = append(forms, append(append(slices.Clone(name), command.args...), "--help"))
		}
		for _, args := range forms {
			root, transport := surfaceRoot(t, false)
			code, stdout, stderr := runSurface(args...)
			if code != ExitOK || stderr != "" || !strings.Contains(stdout, "ktx "+name[0]) || json.Valid([]byte(stdout)) {
				t.Errorf("ktx %s: exit=%d stdout=%.120q stderr=%q, want help", strings.Join(args, " "), code, stdout, stderr)
			}
			if transport.requests != 0 {
				t.Errorf("ktx %s made %d network requests", strings.Join(args, " "), transport.requests)
			}
			err := filepath.WalkDir(root, func(path string, _ fs.DirEntry, err error) error {
				if err == nil && path != root {
					t.Errorf("ktx %s wrote %s", strings.Join(args, " "), path)
				}
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
		}
	})
}

func TestCommandSurfaceRejectsExtraArguments(t *testing.T) {
	eachSurfaceCommand(t, func(t *testing.T, name []string, command surfaceCommand) {
		if command.format == formatChild {
			t.Skip("arguments belong to the wrapped command")
		}
		_, transport := surfaceRoot(t, true)
		for _, extra := range []string{"surface-extra", "--surface-extra"} {
			args := slices.Concat(name, command.args, command.operand, []string{extra})
			code, stdout, stderr := runSurface(args...)
			if code != ExitUsage || stdout != "" || !strings.Contains(stderr, `"code":"usage"`) {
				t.Errorf("ktx %s: exit=%d stdout=%q stderr=%q, want a usage error", strings.Join(args, " "), code, stdout, stderr)
			}
		}
		if transport.requests != 0 {
			t.Errorf("rejected arguments still made %d network requests", transport.requests)
		}
	})
}

func TestCommandSurfaceHonorsFormat(t *testing.T) {
	eachSurfaceCommand(t, func(t *testing.T, name []string, command surfaceCommand) {
		run := func(global string, extra ...string) (int, string, string) {
			surfaceRoot(t, true)
			var args []string
			if global != "" {
				args = []string{"--format", global}
			}
			return runSurface(append(append(append(args, name...), command.args...), extra...)...)
		}
		if command.format == formatChild {
			// After the command name it belongs to the wrapped command.
			if code, stdout, stderr := run("json", "true"); code != ExitUsage || stdout != "" {
				t.Errorf("global --format: exit=%d stdout=%q stderr=%q, want a usage error", code, stdout, stderr)
			}
			return
		}
		if code, stdout, stderr := run("", "--format", "surface"); code != ExitUsage || stdout != "" {
			t.Errorf("--format surface: exit=%d stdout=%q stderr=%q, want a usage error", code, stdout, stderr)
		}
		switch command.format {
		case formatJSON:
			for _, form := range []struct {
				global string
				local  []string
			}{{"text", nil}, {"", []string{"--format", "text"}}} {
				if code, stdout, stderr := run(form.global, form.local...); code != ExitUsage || stdout != "" {
					t.Errorf("text %+v: exit=%d stdout=%q stderr=%q, want a usage error", form, code, stdout, stderr)
				}
			}
		case formatStored, formatPlain:
			for _, value := range []string{"json", "text"} {
				for _, form := range []struct {
					global string
					local  []string
				}{{value, nil}, {"", []string{"--format", value}}, {"", []string{"--format=" + value}}} {
					code, stdout, stderr := run(form.global, form.local...)
					if code != ExitUsage || stdout != "" || command.offline && !strings.Contains(stderr, "--format is not supported") {
						t.Errorf("%+v: exit=%d stdout=%q stderr=%q, want a usage error naming --format", form, code, stdout, stderr)
					}
				}
			}
			if code, stdout, stderr := run(""); command.offline && (code != ExitOK || stdout == "") {
				t.Errorf("without --format: exit=%d stdout=%q stderr=%q", code, stdout, stderr)
			}
		case formatBoth:
			if code, stdout, stderr := run("", "--json"); code != ExitUsage || stdout != "" {
				t.Errorf("--json: exit=%d stdout=%q stderr=%q, want a usage error", code, stdout, stderr)
			}
			if !command.offline {
				return
			}
			_, defaultOut, _ := run("")
			for _, form := range []struct {
				global, format string
				local          []string
			}{{"json", FormatJSON, nil}, {"", FormatJSON, []string{"--format", "json"}}, {"text", FormatText, nil}, {"", FormatText, []string{"--format=text"}}} {
				code, stdout, stderr := run(form.global, form.local...)
				wantJSON := form.format == FormatJSON
				if code != ExitOK || stdout == "" || json.Valid([]byte(stdout)) != wantJSON {
					t.Errorf("%+v: exit=%d stdout=%.160q stderr=%q", form, code, stdout, stderr)
				}
			}
			if !json.Valid([]byte(defaultOut)) {
				t.Errorf("default output = %.160q, want JSON", defaultOut)
			}
		}
	})
}

func TestCommandSurfaceReportsUnknownIDsAsNotFound(t *testing.T) {
	eachSurfaceCommand(t, func(t *testing.T, name []string, command surfaceCommand) {
		if command.unknown == nil {
			t.Skip("takes no ID")
		}
		surfaceRoot(t, true)
		for _, unknown := range command.unknown {
			args := append(slices.Clone(name), unknown...)
			code, stdout, stderr := runSurface(args...)
			if code != ExitNotFound || stdout != "" || !strings.Contains(stderr, `"code":"not-found"`) {
				t.Errorf("ktx %s: exit=%d stdout=%q stderr=%q, want not found", strings.Join(args, " "), code, stdout, stderr)
			}
		}
	})
}

// Every command an error or help page tells the reader to run must exist.
func TestCommandSurfaceHelpNamesWorkingDatabasePathCommand(t *testing.T) {
	eachSurfaceCommand(t, func(t *testing.T, name []string, _ surfaceCommand) {
		surfaceRoot(t, false)
		_, stdout, _ := runSurface(append(slices.Clone(name), "--help")...)
		if strings.Contains(stdout, "'ktx db --path'") {
			t.Error("help points to 'ktx db --path', which needs a value; the command is 'ktx db path'")
		}
	})
}

func TestWriteIDRuleAndDuplicate(t *testing.T) {
	t.Setenv("KTX_DB", t.TempDir()+"/ktx.db")
	d, _ := writeTestDB(t)
	preSeedSession(t, d, "zyxwvutsrqponmlk")
	write := func(id, output string) (int, string) {
		payload, _ := json.Marshal(map[string]any{"id": id, "session_id": "zyxwvutsrqponmlk", "tool": "bash", "output": output, "timestamp": "2026-06-26T12:00:00Z"})
		var stdout, stderr bytes.Buffer
		code := runWriteWith(nil, Options{Format: FormatJSON}, bytes.NewReader(payload), &stdout, &stderr)
		return code, stderr.String()
	}
	for _, id := range []string{"short", "ABCDEFGHIJKLMNOP", "abcdefghijklmno1", "abcdefghijklmnopq", "abcdefghijklmnop\n"} {
		if code, stderr := write(id, "x"); code != ExitUsage || !strings.Contains(stderr, "16 lowercase letters") {
			t.Errorf("id %q: exit=%d stderr=%q, want a usage error", id, code, stderr)
		}
	}
	if code, stderr := write("abcdefghijklmnop", "first"); code != ExitOK {
		t.Fatalf("write: exit=%d stderr=%q", code, stderr)
	}
	for _, output := range []string{"first", "second"} {
		if code, stderr := write("abcdefghijklmnop", output); code != ExitConflict || !strings.Contains(stderr, "ktx get abcdefghijklmnop") {
			t.Errorf("duplicate %q: exit=%d stderr=%q, want a conflict naming ktx get", output, code, stderr)
		}
	}
	stored, err := d.GetToolCall("abcdefghijklmnop")
	if err != nil || stored.Output != "first" || countRows(t, d, "tool_calls") != 1 {
		t.Fatalf("stored = %+v, err = %v, want the first record only", stored, err)
	}
	if err := d.PersistToolCall(stored); !errors.Is(err, dbpkg.ErrToolCallConflict) {
		t.Fatalf("persist error = %v, want a conflict", err)
	}
}

func TestConfigShowReportsSettingsInEffect(t *testing.T) {
	surfaceRoot(t, false)
	hookWriteUserConfig(t, `[pipeline.default]
stages = ["head:10"]
timeout = "5s"
recover_footer = true

[pipeline.quiet]
stages = []
timeout = "750ms"
recover_footer = false

[pipeline.inherits]
stages = ["strip-ansi"]
`)
	code, stdout, stderr := runSurface("config", "show")
	if code != ExitOK {
		t.Fatalf("exit=%d stderr=%q", code, stderr)
	}
	var got struct {
		Profiles map[string]struct {
			Stages        []string `json:"stages"`
			Timeout       string   `json:"timeout"`
			RecoverFooter bool     `json:"recover_footer"`
		} `json:"profiles"`
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]struct {
		timeout string
		footer  bool
	}{"default": {"5s", true}, "quiet": {"750ms", false}, "inherits": {"5s", true}} {
		if p := got.Profiles[name]; p.Timeout != want.timeout || p.RecoverFooter != want.footer {
			t.Errorf("profile %s = %+v, want %+v", name, p, want)
		}
	}
	_, text, _ := runSurface("config", "show", "--format", "text")
	for _, row := range []string{"default    5s         true            head:10", "quiet      750ms      false           (none)"} {
		if !strings.Contains(text, row) {
			t.Errorf("text = %q, want row %q", text, row)
		}
	}
}

// A comparison that cannot start says why with one code and matching exit.
func TestBenchComparisonSetupErrorsAgreeWithExitCodes(t *testing.T) {
	source := repositoryRoot(t)
	compare := func(extra ...string) []string {
		return append([]string{"bench", "compare", "--spec", "exact-match", "--task", "crossfile-nav", "--model", "a/b"}, extra...)
	}
	rank := []string{"bench", "rank", "--spec", "exact-match", "--task", "crossfile-nav", "--model", "a/b", "--candidate", "sanitize", "--campaign-id", "campaign"}
	for _, test := range []struct {
		name string
		args []string
		code ErrorCode
	}{
		{"conflicting option", compare("--warmup", "2"), CodeUsage},
		{"path instead of an ID", compare("--candidate", "../outside"), CodeUsage},
		{"missing task", []string{"bench", "compare", "--preflight", "--spec", "exact-match"}, CodeUsage},
		{"Docker missing", compare(), CodeInternal},
		{"Docker missing in preflight", compare("--preflight"), CodeInternal},
		{"Docker missing in rank", rank, CodeInternal},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("DOCKER_BIN", "")
			root, _ := surfaceRoot(t, false)
			surfaceBenchmarkInputs(t, source, root)
			// The second try shows that a failed setup leaves the ID free.
			for range 2 {
				code, stdout, stderr := runSurface(test.args...)
				if code != test.code.ExitCode() || stdout != "" || !strings.Contains(stderr, `"code":"`+string(test.code)+`"`) {
					t.Errorf("exit=%d stdout=%q stderr=%q, want %s", code, stdout, stderr, test.code)
				}
			}
			if entries, err := os.ReadDir(filepath.Join(root, ".ktx", "experiments")); err == nil && len(entries) != 0 {
				t.Errorf("failed setup left %v", entries)
			}
		})
	}
	for _, args := range [][]string{append(compare(), "--experiment-id", "taken"), append(rank[:len(rank)-1:len(rank)-1], "taken")} {
		root, _ := surfaceRoot(t, false)
		surfaceBenchmarkInputs(t, source, root)
		t.Setenv("DOCKER_BIN", "/bin/false")
		if err := os.MkdirAll(filepath.Join(root, ".ktx", "experiments", "taken"), 0o755); err != nil {
			t.Fatal(err)
		}
		if code, stdout, stderr := runSurface(args...); code != ExitConflict || stdout != "" || !strings.Contains(stderr, `"code":"conflict"`) {
			t.Errorf("ktx %s: exit=%d stdout=%q stderr=%q, want a conflict", strings.Join(args, " "), code, stdout, stderr)
		}
	}
}

// surfaceBenchmarkInputs copies the registered specs, tasks and pipelines a
// comparison reads from its checkout.
func surfaceBenchmarkInputs(t *testing.T, source, root string) {
	t.Helper()
	for _, name := range []string{"contracts", "pipelines", "specs", "tasks"} {
		path := filepath.Join("tools", "bench", name)
		if err := os.CopyFS(filepath.Join(root, path), os.DirFS(filepath.Join(source, path))); err != nil {
			t.Fatal(err)
		}
	}
}

func TestHookFlatIDRule(t *testing.T) {
	d := hookTestDB(t)
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	run := func(payload string) (string, error) {
		var stdout, stderr bytes.Buffer
		_, err := hookLogic(strings.NewReader(payload), d, &stdout, &stderr)
		return stdout.String(), err
	}
	for _, id := range []string{"short", "ABCDEFGHIJKLMNOP", "call_01HXYZ", "abcdefghijklmno1"} {
		stdout, err := run(`{"id":"` + id + `","tool":"bash","output":"x"}`)
		var typed *Error
		if !errors.As(err, &typed) || typed.Code != CodeUsage || !strings.Contains(typed.Message, "16 lowercase letters") || !strings.Contains(typed.Message, "omit id") || stdout != "" {
			t.Errorf("id %q: stdout=%q err=%v, want a usage error that says how to fix it", id, stdout, err)
		}
	}
	assertNoEvidenceWritten(t, d)
	for _, payload := range []string{`{"id":"abcdefghijklmnop","tool":"bash","output":"x"}`, `{"tool":"bash","output":"x"}`, `{"id":"","tool":"bash","output":"x"}`} {
		stdout, err := run(payload)
		var envelope hookEnvelope
		if err != nil || json.Unmarshal([]byte(stdout), &envelope) != nil || !dbpkg.IDPattern.MatchString(envelope.SourceID) {
			t.Errorf("%s: stdout=%q err=%v, want a valid source ID", payload, stdout, err)
		}
	}
	// Adapters derive the ID themselves and ignore one in the payload.
	if _, err := run(`{"runtime":"opencode","id":"prt_1","input":{"tool":"bash","sessionID":"ses","callID":"call","args":{"command":"true"}},"output":{"output":"x"}}`); err != nil {
		t.Errorf("adapter payload: %v", err)
	}
}

// Records stored under other IDs by earlier versions stay readable.
func TestEarlierIDsStayReadable(t *testing.T) {
	surfaceRoot(t, true)
	d, err := dbpkg.Open(filepath.Join(os.Getenv("XDG_DATA_HOME"), "ktx", "ktx.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := d.PersistToolCall(&dbpkg.ToolCall{ID: "call_01HXYZ", SessionID: surfaceSessionID, Tool: "bash", Output: "old\n", Timestamp: "2026-06-18T12:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if code, stdout, stderr := runSurface("read", "call_01HXYZ"); code != ExitOK || stdout != "old\n" {
		t.Errorf("read: exit=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	for _, args := range [][]string{{"get", "call_01HXYZ"}, {"compress", "call_01HXYZ"}} {
		if code, _, stderr := runSurface(args...); code != ExitOK {
			t.Errorf("ktx %s: exit=%d stderr=%q", args[0], code, stderr)
		}
	}
}

// assertNegativeResultLine checks the sentence that explains exit code 6 to a
// reader who does not know the number.
func assertNegativeResultLine(t *testing.T, stderr, command, reason string) {
	t.Helper()
	var line string
	for candidate := range strings.Lines(stderr) {
		if strings.Contains(candidate, "check completed, result negative") {
			line = strings.TrimSpace(candidate)
		}
	}
	if !strings.HasPrefix(line, "ktx "+command+": check completed, result negative (exit 6): ") || !strings.Contains(line, reason) || !strings.Contains(line, "This is not a command error.") {
		t.Errorf("stderr = %q, want one line saying why ktx %s answered no (%s)", stderr, command, reason)
	}
}

// A group without a subcommand prints the text of --help on stderr and fails,
// so that a script which expected work does not take it for success.
func TestCommandSurfaceBareGroupsPrintHelpAndFail(t *testing.T) {
	groups := [][]string{{}, {"bench", "corpus"}}
	for verb, command := range dispatchRegistry {
		if command.opts.Subcommands != nil && !command.opts.RunsBare {
			groups = append(groups, []string{verb})
		}
	}
	for _, group := range groups {
		t.Run("ktx "+strings.Join(group, " "), func(t *testing.T) {
			root, transport := surfaceRoot(t, false)
			_, help, _ := runSurface(append(slices.Clone(group), "--help")...)
			code, stdout, stderr := runSurface(group...)
			if code != ExitUsage || stdout != "" || help == "" || stderr != help {
				t.Errorf("exit=%d stdout=%q stderr=%.200q, want the --help text on stderr and exit 1", code, stdout, stderr)
			}
			if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 || transport.requests != 0 {
				t.Errorf("entries=%v err=%v requests=%d, want no effect", entries, err, transport.requests)
			}
		})
	}
}

// An ID of the wrong kind is a usage error that says what the ID is and names a
// command that works with it.
func TestCommandSurfaceExplainsWrongKindsOfID(t *testing.T) {
	ids := map[string]string{"tool call": surfaceCallID, "session": surfaceSessionID, "compressed output": surfaceCompressedID}
	accepts := map[string][]string{
		"read": {"tool call"}, "get": {"tool call", "session"}, "compress": {"tool call"}, "decompress": {"compressed output"},
	}
	for verb, accepted := range accepts {
		for kind, id := range ids {
			t.Run(verb+"/"+kind, func(t *testing.T) {
				surfaceRoot(t, true)
				code, stdout, stderr := runSurface(verb, id)
				if slices.Contains(accepted, kind) {
					if code != ExitOK || stdout == "" {
						t.Errorf("exit=%d stdout=%q stderr=%q, want success", code, stdout, stderr)
					}
					return
				}
				if code != ExitUsage || stdout != "" || !strings.Contains(stderr, "is a "+kind+" ID") {
					t.Fatalf("exit=%d stdout=%q stderr=%q, want a usage error naming a %s ID", code, stdout, stderr, kind)
				}
				_, rest, _ := strings.Cut(stderr, "`ktx ")
				suggested, _, found := strings.Cut(rest, "`")
				if !found {
					t.Fatalf("stderr = %q names no command", stderr)
				}
				if code, stdout, stderr := runSurface(strings.Fields(suggested)...); code != ExitOK || stdout == "" {
					t.Errorf("suggested ktx %s: exit=%d stdout=%q stderr=%q", suggested, code, stdout, stderr)
				}
			})
		}
	}
}

// Every command that can answer no is declared, says so in its help, and goes
// through the one function that explains exit code 6.
func TestCommandSurfaceExplainsNegativeResults(t *testing.T) {
	sources, err := filepath.Glob(filepath.Join(repositoryRoot(t), "internal", "cli", "*.go"))
	if err != nil || len(sources) == 0 {
		t.Fatalf("sources = %d, err = %v", len(sources), err)
	}
	for name := range negativeResults {
		if _, ok := commandSurface[name]; !ok {
			t.Errorf("negativeResults lists ktx %s, which is not a command", name)
		}
		surfaceRoot(t, false)
		_, help, _ := runSurface(append(strings.Fields(name), "--help")...)
		if !strings.Contains(help, "Exit codes:") || !strings.Contains(help, "\n  6  check completed, result negative") {
			t.Errorf("ktx %s --help does not explain exit code 6", name)
		}
	}
	surfaceRoot(t, false)
	_, help, _ := runSurface("--help")
	for code := range ExitNegativeResult + 1 {
		if !strings.Contains(help, fmt.Sprintf("\n  %d  ", code)) {
			t.Errorf("ktx --help does not list exit code %d", code)
		}
	}
	calls := regexp.MustCompile(`reportNegativeResult\([^,]+, "([^"]+)"`)
	reported := map[string]bool{}
	for _, source := range sources {
		if strings.HasSuffix(source, "_test.go") || filepath.Base(source) == "negative_result.go" {
			continue
		}
		text := readDocumentationFile(t, source)
		if filepath.Base(source) != "errors.go" && strings.Contains(text, "ExitNegativeResult") {
			t.Errorf("%s uses ExitNegativeResult directly; reportNegativeResult prints the reason too", filepath.Base(source))
		}
		for _, call := range calls.FindAllStringSubmatch(text, -1) {
			reported[call[1]] = true
			if _, ok := negativeResults[call[1]]; !ok {
				t.Errorf("ktx %s reports a negative result but is not in negativeResults", call[1])
			}
		}
	}
	for name := range negativeResults {
		if !reported[name] {
			t.Errorf("negativeResults lists ktx %s, which never reports one", name)
		}
	}
}

func TestDoctorNegativeResultNamesFailedChecks(t *testing.T) {
	surfaceRoot(t, false)
	code, stdout, stderr := runSurface("doctor")
	if code != ExitNegativeResult || !json.Valid([]byte(stdout)) {
		t.Errorf("exit=%d stdout=%q", code, stdout)
	}
	assertNegativeResultLine(t, stderr, "doctor", "failed checks: database_exists")
}
