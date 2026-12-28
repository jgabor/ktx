package cli

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	dbpkg "github.com/jgabor/ktx/internal/db"
	"github.com/jgabor/ktx/internal/parser"
)

// OpenCode 2 renamed the shell tool and the call ID field. The hook and the
// wrapper stream must still agree on one bash call.
func TestOpenCode2HookAndStreamRecordTheSameCall(t *testing.T) {
	d := hookTestDB(t)
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	hook := `{"runtime":"opencode","opencode_version":"2.6.7","input":{"tool":"shell","sessionID":"ses_2","callID":"call_2","args":{"command":"false"}},"output":{"output":"failed\n","metadata":{"status":"completed","exit":1}}}`
	var stdout, stderr bytes.Buffer
	if _, err := hookLogic(strings.NewReader(hook), d, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	call, err := d.GetToolCall(mustOpenCodeID(t, "ses_2", "call_2"))
	if err != nil {
		t.Fatal(err)
	}
	if call.Tool != "bash" || call.ExitCode == nil || *call.ExitCode != 1 || call.IsError == nil || !*call.IsError {
		t.Fatalf("hook call = %+v", call)
	}

	stream := `{"type":"tool_use","timestamp":1,"sessionID":"ses_2","part":{"partID":"prt_9","sessionID":"ses_2","messageID":"msg_2","type":"tool","id":"call_2","tool":"shell","state":{"status":"completed","input":{"command":"false"},"output":"failed\n","title":"shell","metadata":{"metadata":{"status":"completed","truncated":false,"exit":1},"content":[{"type":"text","text":"failed\n"},{"type":"text","text":"Exit code: 1"}],"providerCall":{"executed":false},"providerResult":{"executed":false}},"time":{"start":1,"end":2}}}}`
	parsed, native, ok := parser.ParseEventWithCorrelation([]byte(stream))
	if !ok || !native.Trusted || native.SessionID != "ses_2" || native.CallID != "call_2" {
		t.Fatalf("stream correlation = %+v, %t", native, ok)
	}
	if parsed.Tool != call.Tool || parsed.Input != call.Input || parsed.Output != call.Output || parsed.ExitCode == nil || *parsed.ExitCode != 1 || parsed.IsError == nil || !*parsed.IsError {
		t.Fatalf("stream call = %+v, want the hook's %+v", parsed, call)
	}
}

// Without a version the payload is OpenCode 1's, where shell can only be some
// other tool.
func TestOpenCode1ShellToolKeepsItsName(t *testing.T) {
	d := hookTestDB(t)
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	var stdout, stderr bytes.Buffer
	if _, err := hookLogic(strings.NewReader(openCodeHookPayload(t, "ses_1", "call_1", "shell", `{"a":1}`, "x")), d, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	call, err := d.GetToolCall(mustOpenCodeID(t, "ses_1", "call_1"))
	if err != nil {
		t.Fatal(err)
	}
	if call.Tool != "shell" {
		t.Fatalf("tool = %q, want shell", call.Tool)
	}
}

func TestTelemetryRecordOpenCodeVersion(t *testing.T) {
	for _, test := range []struct{ name, field, want string }{
		{"OpenCode 1 plugin sends none", ``, "1.18.5"},
		{"OpenCode 2", `,"opencode_version":"2.6.7"`, "2.6.7"},
		{"older than supported", `,"opencode_version":"2.5.0"`, ""},
		{"later major", `,"opencode_version":"3.0.0"`, ""},
		{"development build", `,"opencode_version":"0.0.0-dev"`, ""},
		{"empty", `,"opencode_version":""`, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			d, err := dbpkg.OpenMemory()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { d.Close() })
			record := `{"session_id":"ses","message_id":"msg","part_id":"prt","ordinal":1,"reason":"stop","cost":0,"tokens":{"input":1,"output":2,"reasoning":0,"cache_read":0,"cache_write":0}` + test.field + `}`
			var stdout, stderr bytes.Buffer
			_, err = telemetryLogic([]string{"record", "--ack"}, FormatJSON, strings.NewReader(record), d, &stdout, &stderr)
			if test.want == "" {
				if err == nil || !strings.Contains(err.Error(), "is not supported") || stdout.Len() != 0 {
					t.Fatalf("error = %v, stdout = %q", err, stdout.String())
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var ack telemetryRecordAck
			if err := json.Unmarshal(stdout.Bytes(), &ack); err != nil || !ack.Durable || ack.Observation.RuntimeVersion != test.want {
				t.Fatalf("ack = %s, %v", stdout.String(), err)
			}
		})
	}
}

// A command still running in the background, and a call that failed, have no
// exit code.
func TestOpenCode2StreamOutcomesWithoutExit(t *testing.T) {
	for state, wantError := range map[string]bool{
		`{"status":"completed","input":{},"output":"","metadata":{"metadata":{"status":"running"},"content":[]}}`: false,
		`{"status":"error","input":{},"error":"denied","metadata":{"providerCall":{"executed":false}}}`:           true,
	} {
		line := `{"type":"tool_use","sessionID":"ses","part":{"partID":"prt","type":"tool","id":"call","tool":"shell","state":` + state + `}}`
		call, _, ok := parser.ParseEventWithCorrelation([]byte(line))
		if !ok || call.ExitCode != nil || call.IsError == nil || *call.IsError != wantError {
			t.Errorf("state %s = %+v", state, call)
		}
	}
}
