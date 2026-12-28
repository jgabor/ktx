package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/jgabor/ktx/internal/config"
	dbpkg "github.com/jgabor/ktx/internal/db"
)

const recoverySourceID = "abcdefghijklmnop"

// recoveryHookRuntime delivers one shell call through a hook ingress and
// returns the source ID and the output the agent sees.
type recoveryHookRuntime struct {
	name    string
	deliver func(t *testing.T, d *dbpkg.DB, command, output string) (sourceID, delivered string)
}

func recoveryHookRuntimes() []recoveryHookRuntime {
	run := func(t *testing.T, d *dbpkg.DB, payload, runtime string) []byte {
		t.Helper()
		var stdout, stderr bytes.Buffer
		if _, err := hookLogicFor(strings.NewReader(payload), d, &stdout, &stderr, runtime); err != nil {
			t.Fatalf("hook: %v (stderr=%q)", err, stderr.String())
		}
		return stdout.Bytes()
	}
	envelope := func(t *testing.T, stdout []byte) (string, string) {
		t.Helper()
		var got hookEnvelope
		if err := json.Unmarshal(stdout, &got); err != nil {
			t.Fatalf("envelope %q: %v", stdout, err)
		}
		return got.SourceID, got.Output
	}
	openCode := func(tool, version string) func(*testing.T, *dbpkg.DB, string, string) (string, string) {
		return func(t *testing.T, d *dbpkg.DB, command, output string) (string, string) {
			t.Helper()
			payload := map[string]any{
				"runtime": "opencode",
				"input":   map[string]any{"tool": tool, "sessionID": "ses", "callID": "call", "args": map[string]any{"command": command}},
				"output":  map[string]any{"output": output, "metadata": map[string]any{"exit": 0}},
			}
			if version != "" {
				payload["opencode_version"] = version
			}
			return envelope(t, run(t, d, marshalClaudeCode(t, payload), ""))
		}
	}
	return []recoveryHookRuntime{
		{"OpenCode 1", openCode("bash", "")},
		{"OpenCode 2", openCode("shell", "2.6.7")},
		{"Codex", func(t *testing.T, d *dbpkg.DB, command, output string) (string, string) {
			t.Helper()
			stdout := run(t, d, codexPayloadFor(t, "ses", "call", "Bash", map[string]any{"command": command}, output), "")
			var got codexHookOutput
			if err := json.Unmarshal(stdout, &got); err != nil {
				t.Fatal(err)
			}
			if got.Decision == "block" {
				output = got.Reason
			}
			return mustCodexID(t, "ses", "call"), output
		}},
		{"Claude Code", func(t *testing.T, d *dbpkg.DB, command, output string) (string, string) {
			t.Helper()
			event := claudeCodeEvent("ses", "call", claudeCodeBashResponse(output))
			event["tool_input"] = map[string]any{"command": command, "description": "Get the full output"}
			stdout := run(t, d, marshalClaudeCode(t, event), "claude-code")
			var got struct {
				HookSpecificOutput *struct {
					UpdatedToolOutput struct {
						Stdout string `json:"stdout"`
					} `json:"updatedToolOutput"`
				} `json:"hookSpecificOutput"`
			}
			if err := json.Unmarshal(stdout, &got); err != nil {
				t.Fatal(err)
			}
			if got.HookSpecificOutput != nil {
				output = got.HookSpecificOutput.UpdatedToolOutput.Stdout
			}
			return mustClaudeCodeID(t, "ses", "call"), output
		}},
		{"flat JSON input", func(t *testing.T, d *dbpkg.DB, command, output string) (string, string) {
			t.Helper()
			input := marshalClaudeCode(t, map[string]any{"command": command})
			return envelope(t, run(t, d, marshalClaudeCode(t, map[string]any{"tool": "bash", "input": input, "output": output}), ""))
		}},
		{"flat command input", func(t *testing.T, d *dbpkg.DB, command, output string) (string, string) {
			t.Helper()
			return envelope(t, run(t, d, marshalClaudeCode(t, map[string]any{"tool": "bash", "input": command, "output": output}), ""))
		}},
	}
}

func recoveryHookDB(t *testing.T, stage string) *dbpkg.DB {
	t.Helper()
	return setupClaudeCodeHookTest(t, fmt.Sprintf("[pipeline.default]\nstages = [%q]\nrecover_footer = true\n", stage))
}

func TestHookNeverCompressesDirectRecovery(t *testing.T) {
	output := strings.Repeat("recovered line with some padding <&>\n", 300)
	for _, stage := range []string{"keep-ends:2:1", "head:3", "truncate:100", "token-budget:50"} {
		for _, runtime := range recoveryHookRuntimes() {
			t.Run(stage+"/"+runtime.name, func(t *testing.T) {
				for _, command := range []string{
					"ktx read " + recoverySourceID,
					"ktx get " + recoverySourceID,
					"ktx decompress " + recoverySourceID,
					"ktx read " + recoverySourceID + " 2>&1",
					" ktx  read\t" + recoverySourceID + "  2>&1 \n",
				} {
					d := recoveryHookDB(t, stage)
					sourceID, delivered := runtime.deliver(t, d, command, output)
					if delivered != output {
						t.Fatalf("%q: delivered %d bytes, want the %d original bytes", command, len(delivered), len(output))
					}
					if n := countRows(t, d, "compressed"); n != 0 {
						t.Fatalf("%q: %d artifacts, want none", command, n)
					}
					disposition, err := d.GetCompressionDisposition(sourceID)
					if err != nil {
						t.Fatal(err)
					}
					if disposition.Disposition != dbpkg.CompressionDispositionIntentionalPassthrough || disposition.PassthroughReason != "" || disposition.Profile != "" || disposition.Route != "" {
						t.Fatalf("%q: disposition = %+v, want intentional passthrough without a profile", command, disposition)
					}
					source, err := d.GetToolCall(sourceID)
					if err != nil {
						t.Fatal(err)
					}
					if source.Output != output {
						t.Fatalf("%q: stored output differs from the original", command)
					}
					// Each command needs a database of its own: the runtimes
					// derive the same source ID every time.
					t.Setenv("KTX_DB", "")
				}
			})
		}
	}
}

func TestHookCompressesCompoundRecovery(t *testing.T) {
	const read = "ktx read " + recoverySourceID
	output := strings.Repeat("recovered line with some padding <&>\n", 300)
	commands := []string{
		read + " | head -50",
		read + " | cat",
		read + " 2>&1 | cat",
		read + "; true",
		read + " && true",
		read + " || true",
		"true && " + read,
		read + " &",
		read + "\ntrue",
		"true\n" + read,
		"ktx read\n" + recoverySourceID,
		read + " > out.txt",
		read + " 2>/dev/null",
		read + " 2>&1 >out.txt",
		read + " < /dev/null",
		"echo $(" + read + ")",
		"echo `" + read + "`",
		"cat <(" + read + ")",
		"(" + read + ")",
		"ktx read $(cat id)",
		"ktx read $ID",
		"ktx read",
		"ktx read --help",
		read + " extra",
		"FOO=1 " + read,
		"sudo " + read,
		"/usr/bin/" + read,
		"xktx read " + recoverySourceID,
		"ktx list " + recoverySourceID,
		"ktx compress " + recoverySourceID,
	}
	for _, runtime := range recoveryHookRuntimes() {
		t.Run(runtime.name, func(t *testing.T) {
			for _, command := range commands {
				d := recoveryHookDB(t, "keep-ends:2:1")
				sourceID, delivered := runtime.deliver(t, d, command, output)
				if len(delivered) >= len(output) || !strings.Contains(delivered, "`ktx read "+sourceID+"`") {
					t.Errorf("%q: delivered %d of %d bytes, want compressed output with a footer", command, len(delivered), len(output))
				}
				if n := countRows(t, d, "compressed"); n != 1 {
					t.Errorf("%q: %d artifacts, want 1", command, n)
				}
				t.Setenv("KTX_DB", "")
			}
		})
	}
}

// The exemption belongs to the shell tool; another tool that happens to carry
// the same command text compresses.
func TestHookCompressesRecoveryTextFromOtherTools(t *testing.T) {
	output := strings.Repeat("some other tool's line with padding\n", 300)
	d := recoveryHookDB(t, "keep-ends:2:1")
	input := `{"command":"ktx read ` + recoverySourceID + `"}`
	var stdout, stderr bytes.Buffer
	if _, err := hookLogic(strings.NewReader(openCodeHookPayload(t, "ses", "call", "webfetch", input, output)), d, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, d, "compressed"); n != 1 {
		t.Fatalf("artifacts = %d, want 1", n)
	}
}

// An agent that follows the footer gets the original back byte for byte: the
// hook trims the first call, `ktx read` prints what it dropped, and the hook
// leaves that print alone.
func TestRecoveryFooterCommandReturnsTheOriginalThroughTheHook(t *testing.T) {
	original := "first\n" + strings.Repeat("\tmiddle <&> \"quoted\" \\ 界\r\n", 200) + "last without newline"
	for _, runtime := range recoveryHookRuntimes() {
		t.Run(runtime.name, func(t *testing.T) {
			d := recoveryHookDB(t, "keep-ends:2:1")
			sourceID, trimmed := runtime.deliver(t, d, "make", original)
			if len(trimmed) >= len(original) {
				t.Fatal("the first call was not compressed")
			}
			_, rest, found := strings.Cut(trimmed, "get full output with `")
			command, _, closed := strings.Cut(rest, "`")
			if !found || !closed || command != "ktx read "+sourceID {
				t.Fatalf("footer command = %q in %q", command, trimmed)
			}
			var stdout, stderr bytes.Buffer
			if code := runWith(strings.Fields(command)[1:], &stdout, &stderr); code != ExitOK {
				t.Fatalf("%s: exit %d, stderr=%q", command, code, stderr.String())
			}

			t.Setenv("KTX_DB", "")
			d = recoveryHookDB(t, "keep-ends:2:1")
			if _, recovered := runtime.deliver(t, d, command, stdout.String()); recovered != original {
				t.Fatalf("recovered %d bytes, want the %d original bytes", len(recovered), len(original))
			}
		})
	}
}

// Offline estimates of the hook's savings leave out what the hook does not
// compress, and still count a compound command.
func TestOfflineEstimatesPassDirectRecoveryThrough(t *testing.T) {
	const direct, compound = "ktx read " + recoverySourceID, "ktx read " + recoverySourceID + " | cat"
	output := strings.Repeat("recovered line with some padding\n", 100)
	cfg := &config.Config{PipelineDefault: []string{"head:1"}}
	input := func(command string) string { return `{"command":"` + command + `"}` }

	replay := func(commands ...string) map[string]any {
		var calls []*dbpkg.ToolCall
		for _, command := range commands {
			calls = append(calls, &dbpkg.ToolCall{Tool: "bash", Input: input(command), Output: output})
		}
		return measureReplayCompression(calls, cfg)
	}
	section := replay(direct)
	if section["baseline_bytes"] != int64(len(output)) || section["compressed_bytes"] != int64(len(output)) || section["bytes_saved"] != int64(0) {
		t.Errorf("direct replay = %v, want no savings", section)
	}
	if runs := section["pipeline_runs"].([]replayPipelineRun); len(runs) != 0 {
		t.Errorf("direct replay runs = %+v, want none", runs)
	}
	section = replay(direct, compound)
	if runs := section["pipeline_runs"].([]replayPipelineRun); section["bytes_saved"].(int64) <= 0 || len(runs) != 1 || runs[0].Calls != 1 || runs[0].Profile != "default" {
		t.Errorf("mixed replay = %v, want savings and one run from the compound call only", section)
	}

	for name, evaluate := range map[string]func(string, []screenCase, [][]byte, *config.Config) screenResult{
		"screen": evaluateScreenConfiguration, "optimize": evaluateOptimizeConfiguration,
	} {
		run := func(command string) screenResult {
			return evaluate("config", []screenCase{{Tool: "bash", Input: json.RawMessage(input(command))}}, [][]byte{[]byte(output)}, cfg)
		}
		if got := run(direct); got.NetBytesSaved != 0 || got.Dispositions["intentional_passthrough"] != 1 {
			t.Errorf("%s of a direct call = %+v, want intentional passthrough", name, got)
		}
		if got := run(compound); got.NetBytesSaved <= 0 || got.Dispositions["transformed"] != 1 {
			t.Errorf("%s of a compound call = %+v, want compression", name, got)
		}
	}
}
