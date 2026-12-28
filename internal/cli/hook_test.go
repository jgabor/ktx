package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jgabor/ktx/internal/benchcontract"
	"github.com/jgabor/ktx/internal/config"
	dbpkg "github.com/jgabor/ktx/internal/db"
	"github.com/jgabor/ktx/internal/identity"
	"github.com/jgabor/ktx/internal/pipeline"
)

var idPattern = regexp.MustCompile(`^[a-z]{16}$`)

func hookTestDB(t *testing.T) *dbpkg.DB {
	t.Helper()
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	path := os.Getenv("KTX_DB")
	if path == "" {
		path = t.TempDir() + "/ktx.db"
		t.Setenv("KTX_DB", path)
	}
	d, err := dbpkg.Open(path)
	if err != nil {
		t.Fatalf("dbpkg.Open(%q): %v", path, err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

func hookChdirTemp(t *testing.T) {
	t.Helper()
	prev, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	dir := t.TempDir()
	if err := os.Chdir(dir); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(prev) })
}

func hookWriteFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// hookWriteUserConfig writes content to the user-level config path
// ($XDG_CONFIG_HOME/ktx/ktx.toml). Requires XDG_CONFIG_HOME to be set
// (tests set it via t.Setenv before calling this helper).
func hookWriteUserConfig(t *testing.T, content string) {
	t.Helper()
	xdg := os.Getenv("XDG_CONFIG_HOME")
	if xdg == "" {
		t.Fatal("XDG_CONFIG_HOME not set")
	}
	hookWriteFile(t, filepath.Join(xdg, "ktx", "ktx.toml"), content)
}

type sourceAcceptanceWriter struct {
	database *dbpkg.DB
	sourceID string
	original string
	output   bytes.Buffer
}

func (writer *sourceAcceptanceWriter) Write(data []byte) (int, error) {
	source, err := writer.database.GetToolCall(writer.sourceID)
	if err != nil {
		return 0, fmt.Errorf("source is not accepted before envelope output: %w", err)
	}
	if source.Output != writer.original {
		return 0, fmt.Errorf("accepted source output = %q, want %q", source.Output, writer.original)
	}
	return writer.output.Write(data)
}

func TestHook_Identity(t *testing.T) {
	d := hookTestDB(t)
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	payload := `{"id":"hooktestabxxxxxx","tool":"bash","input":"echo hello","output":"hello\nline 2\nline 3\nline 4\nline 5\n","content_hash":"","timestamp":"2026-07-01T12:00:00Z"}`

	var stdout, stderr bytes.Buffer
	_, err := hookLogic(strings.NewReader(payload), d, &stdout, &stderr)
	if err != nil {
		t.Fatalf("hookLogic: %v", err)
	}

	var env hookEnvelope
	if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
		t.Fatalf("parse envelope: %v\nstdout=%s", err, stdout.String())
	}
	if env.Output != "hello\nline 2\nline 3\nline 4\nline 5\n" {
		t.Errorf("output = %q, want original (passthrough)", env.Output)
	}
	if env.CompressedID != nil {
		t.Errorf("compressed_id = %v, want null (no pipeline)", env.CompressedID)
	}
	if env.SourceID != "hooktestabxxxxxx" {
		t.Errorf("source_id = %q, want hooktestabxxxxxx", env.SourceID)
	}

	source, err := d.GetToolCall("hooktestabxxxxxx")
	if err != nil {
		t.Fatalf("GetToolCall: %v", err)
	}
	if source.Output != "hello\nline 2\nline 3\nline 4\nline 5\n" {
		t.Errorf("persisted output = %q, want original", source.Output)
	}
	if source.Producer == nil || *source.Producer != dbpkg.ProducerHook {
		t.Errorf("source producer = %v, want hook", source.Producer)
	}
}

func TestHook_WithPipeline(t *testing.T) {
	d := hookTestDB(t)
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	// Footer off: short fixtures would trip the footer anti-worsening gate.
	hookWriteUserConfig(t, `[pipeline.default]
stages = ["head:3"]
recover_footer = false
`)

	payload := `{"id":"hookpipeabxxxxxx","tool":"bash","input":"echo hello","output":"line 1\nline 2\nline 3\nline 4\nline 5\n","content_hash":"","timestamp":"2026-07-01T12:00:00Z"}`

	var stdout, stderr bytes.Buffer
	_, err := hookLogic(strings.NewReader(payload), d, &stdout, &stderr)
	if err != nil {
		t.Fatalf("hookLogic: %v", err)
	}

	var env hookEnvelope
	if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
		t.Fatalf("parse envelope: %v\nstdout=%s", err, stdout.String())
	}
	if !strings.HasPrefix(env.Output, "line 1\nline 2\nline 3") {
		t.Errorf("output = %q, want first 3 lines", env.Output)
	}
	if strings.Contains(env.Output, "line 4") {
		t.Errorf("output should NOT contain line 4: %q", env.Output)
	}
	if env.CompressedID == nil {
		t.Fatal("compressed_id is null; want a compressed row id")
	}

	source, _ := d.GetToolCall("hookpipeabxxxxxx")
	if source.Output != "line 1\nline 2\nline 3\nline 4\nline 5\n" {
		t.Errorf("persisted original = %q, want full 5 lines", source.Output)
	}
	artifact, err := d.GetCompressed(*env.CompressedID)
	if err != nil {
		t.Fatal(err)
	}
	if source.Producer == nil || *source.Producer != dbpkg.ProducerHook || artifact.Producer == nil || *artifact.Producer != dbpkg.ProducerHook {
		t.Errorf("hook producers = source %v artifact %v", source.Producer, artifact.Producer)
	}
}

func TestHook_WritesTransformedOutputAfterSourceAcceptance(t *testing.T) {
	d := hookTestDB(t)
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	hookWriteUserConfig(t, `[pipeline.default]
stages = ["head:1"]
recover_footer = false
`)

	const sourceID = "sourcebeforeoutp"
	const original = "line 1\nline 2\nline 3\n"
	payload := `{"id":"` + sourceID + `","tool":"bash","input":"echo hello","output":"` + strings.ReplaceAll(original, "\n", `\n`) + `","timestamp":"2026-07-01T12:00:00Z"}`
	writer := &sourceAcceptanceWriter{database: d, sourceID: sourceID, original: original}
	var stderr bytes.Buffer
	if _, err := hookLogic(strings.NewReader(payload), d, writer, &stderr); err != nil {
		t.Fatal(err)
	}

	var envelope hookEnvelope
	if err := json.Unmarshal(writer.output.Bytes(), &envelope); err != nil {
		t.Fatalf("parse envelope: %v", err)
	}
	if envelope.Output != "line 1\n" || envelope.CompressedID == nil {
		t.Fatalf("envelope = %#v", envelope)
	}
}

func TestHook_JSONGuardRejectsDamagedCompactEnvelope(t *testing.T) {
	d := hookTestDB(t)
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	hookWriteUserConfig(t, `[pipeline.default]
stages = ["unwrap-result", "keep-ends:100:50"]
recover_footer = true
`)

	var text strings.Builder
	for i := 0; i < 200; i++ {
		fmt.Fprintf(&text, "result line %03d\n", i)
	}
	resultText := text.String()
	structured, err := json.Marshal(map[string]any{
		"_meta":             map[string]any{"fastmcp": map[string]any{"wrap_result": true}},
		"content":           []any{map[string]any{"type": "text", "text": resultText}},
		"isError":           false,
		"structuredContent": map[string]any{"result": resultText},
	})
	if err != nil {
		t.Fatalf("marshal structured result: %v", err)
	}
	payload, err := json.Marshal(map[string]any{
		"id":        "hookunwraptestaa",
		"tool":      "kagi_kagi_search_fetch",
		"input":     `{}`,
		"output":    string(structured),
		"timestamp": "2026-07-01T12:00:00Z",
	})
	if err != nil {
		t.Fatalf("marshal hook payload: %v", err)
	}

	var stdout, stderr bytes.Buffer
	if _, err := hookLogic(bytes.NewReader(payload), d, &stdout, &stderr); err != nil {
		t.Fatalf("hookLogic: %v (stderr=%q)", err, stderr.String())
	}

	var env hookEnvelope
	if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
		t.Fatalf("parse envelope: %v\nstdout=%s", err, stdout.String())
	}
	if env.CompressedID != nil {
		t.Fatalf("compressed_id = %q, want null for rejected transformation", *env.CompressedID)
	}
	if env.Output != string(structured) {
		t.Errorf("output = %q, want original JSON envelope", env.Output)
	}
	if !json.Valid([]byte(env.Output)) {
		t.Errorf("output is malformed JSON: %q", env.Output)
	}

	source, err := d.GetToolCall("hookunwraptestaa")
	if err != nil {
		t.Fatalf("GetToolCall: %v", err)
	}
	if source.Output != string(structured) {
		t.Error("persisted source output does not match the original JSON envelope")
	}
	recovered, err := d.GetSourceOutput("hookunwraptestaa")
	if err != nil {
		t.Fatalf("GetSourceOutput: %v", err)
	}
	if recovered != string(structured) {
		t.Error("recovered output does not match the original JSON envelope")
	}
}

func TestHookRetainsByteExactRecoveryAttemptOnlyAfterDeliveredCue(t *testing.T) {
	d := hookTestDB(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	hookWriteUserConfig(t, `[pipeline.default]
stages = ["keep-ends:2:1"]
recover_footer = true
`)
	collectionID, sessionID := "collectionabcdef", "sessionabcdefghi"
	t.Setenv("KTX_COLLECTION_ID", collectionID)
	t.Setenv("KTX_SESSION_ID", sessionID)
	now := time.Now().UTC().Add(-time.Second).Format(time.RFC3339Nano)
	if _, err := d.EnsureCollectionInterval(collectionID, []string{"run"}, now); err != nil {
		t.Fatal(err)
	}
	if err := d.InsertSession(&dbpkg.Session{ID: sessionID, Agent: "opencode", AgentAttributionAuthority: dbpkg.AgentAttributionIdentified, StartedAt: now}); err != nil {
		t.Fatal(err)
	}
	original := strings.Repeat("first\nmiddle\nlast\n", 20)
	initial := map[string]any{"runtime": "opencode", "input": map[string]any{"tool": "bash", "sessionID": "ses_original", "callID": "call_original", "args": map[string]any{"command": "fixture"}}, "output": map[string]any{"output": original, "metadata": map[string]any{"exit": 0}}}
	body, _ := json.Marshal(initial)
	var hookOut, hookErr bytes.Buffer
	if _, err := hookLogic(bytes.NewReader(body), d, &hookOut, &hookErr); err != nil {
		t.Fatal(err)
	}
	var envelope hookEnvelope
	if err := json.Unmarshal(hookOut.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if !envelope.RecoveryCue || envelope.CompressedID == nil {
		t.Fatalf("envelope=%+v", envelope)
	}
	if err := d.AcknowledgeRecoveryCue(dbpkg.RecoveryCueDelivery{CollectionID: collectionID, SourceID: envelope.SourceID, ArtifactID: *envelope.CompressedID, SessionID: sessionID, RuntimeSessionID: "ses_original", RuntimeCallID: "call_original", DeliveredAt: now, Authority: dbpkg.RecoveryDeliveryAuthority}); err != nil {
		t.Fatal(err)
	}
	record, err := d.GetToolCall(envelope.SourceID)
	if err != nil {
		t.Fatal(err)
	}
	recovery := map[string]any{"runtime": "opencode", "input": map[string]any{"tool": "bash", "sessionID": "ses_recovery", "callID": "call_recovery", "args": map[string]any{"command": "ktx read " + envelope.SourceID}}, "output": map[string]any{"output": original, "metadata": map[string]any{"exit": 0}}}
	body, _ = json.Marshal(recovery)
	hookOut.Reset()
	hookErr.Reset()
	if _, err := hookLogic(bytes.NewReader(body), d, &hookOut, &hookErr); err != nil {
		t.Fatal(err)
	}
	var cueSource, state string
	var exact bool
	if err := d.DB().QueryRow(`SELECT cue_source_id,result_state,byte_exact FROM recovery_attempts`).Scan(&cueSource, &state, &exact); err != nil {
		t.Fatal(err)
	}
	if cueSource != envelope.SourceID || state != "succeeded" || !exact {
		t.Fatalf("attempt cue=%q state=%q exact=%v", cueSource, state, exact)
	}
	invoke := func(callID, command, output string, exit any) {
		t.Helper()
		metadata := map[string]any{}
		if exit != nil {
			metadata["exit"] = exit
		}
		payload := map[string]any{"runtime": "opencode", "input": map[string]any{"tool": "bash", "sessionID": "ses_recovery", "callID": callID, "args": map[string]any{"command": command}}, "output": map[string]any{"output": output, "metadata": metadata}}
		encoded, _ := json.Marshal(payload)
		hookOut.Reset()
		hookErr.Reset()
		if _, err := hookLogic(bytes.NewReader(encoded), d, &hookOut, &hookErr); err != nil {
			t.Fatal(err)
		}
	}
	recordJSON, _ := json.Marshal(record)
	invoke("call_failed", "ktx read "+envelope.SourceID, original, 2)
	invoke("call_unknown", "ktx read "+envelope.SourceID, original, nil)
	invoke("call_composed", "ktx read "+envelope.SourceID+" | cat", original, 0)
	invoke("call_changed", "ktx read "+envelope.SourceID, strings.Replace(original, "middle", "Middle", 1), 0)
	invoke("call_trimmed", "ktx read "+envelope.SourceID, strings.TrimSuffix(original, "\n"), 0)
	invoke("call_json", "ktx read "+envelope.SourceID, string(recordJSON)+"\n", 0)
	var attempts, failed, inexact int
	if err := d.DB().QueryRow(`SELECT count(*),sum(result_state='failed'),sum(result_state='succeeded' AND byte_exact=0) FROM recovery_attempts`).Scan(&attempts, &failed, &inexact); err != nil {
		t.Fatal(err)
	}
	if attempts != 5 || failed != 1 || inexact != 3 {
		t.Fatalf("attempts=%d failed=%d inexact=%d, want one exact success, one failure and three successes whose bytes differ", attempts, failed, inexact)
	}
}

func TestRequiredBenchmarkRetainsDeliveredCueAndLinkedRecovery(t *testing.T) {
	d := hookTestDB(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	hookWriteUserConfig(t, `[pipeline.default]
stages = ["keep-ends:2:1"]
recover_footer = true
`)
	interval, err := d.CreateBenchmarkEventInterval("attempt", benchcontract.Runtime, benchcontract.RuntimeVersion, benchcontract.ContractVersion, time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.EnsureCollectionInterval(interval.ID, []string{"run"}, interval.OpenedAt); err != nil {
		t.Fatal(err)
	}
	t.Setenv(benchcontract.SessionEnv, interval.SessionID)
	t.Setenv(benchcontract.IntervalEnv, interval.ID)
	t.Setenv(benchcontract.ContractEnv, benchcontract.ContractVersion)
	t.Setenv(benchcontract.CollectorModeEnv, benchcontract.CollectorRequired)
	if _, err := telemetryLogic([]string{"collector-open"}, FormatJSON, strings.NewReader(`{"epoch_id":"epoch"}`), d, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}

	original := strings.Repeat("first\nmiddle\nlast\n", 20)
	initial, _ := json.Marshal(map[string]any{"runtime": "opencode", "input": map[string]any{"tool": "bash", "sessionID": "ses_original", "callID": "call_original", "args": map[string]any{"command": "fixture"}}, "output": map[string]any{"output": original, "metadata": map[string]any{"exit": 0}}})
	var hookOut, hookErr bytes.Buffer
	if _, err := hookLogic(bytes.NewReader(initial), d, &hookOut, &hookErr); err != nil {
		t.Fatal(err)
	}
	var envelope hookEnvelope
	if err := json.Unmarshal(hookOut.Bytes(), &envelope); err != nil || !envelope.RecoveryCue || envelope.CompressedID == nil {
		t.Fatalf("envelope=%+v err=%v", envelope, err)
	}
	ackInput, _ := json.Marshal(map[string]any{"source_id": envelope.SourceID, "artifact_id": *envelope.CompressedID, "session_id": envelope.KTXSessionID, "runtime_session_id": envelope.RuntimeSessionID, "call_id": envelope.CallID})
	var ack bytes.Buffer
	if err := acknowledgeRecoveryCue(nil, bytes.NewReader(ackInput), d, &ack); err != nil {
		t.Fatal(err)
	}
	var ackValue map[string]any
	if json.Unmarshal(ack.Bytes(), &ackValue) != nil || ackValue["collection_id"] != interval.ID {
		t.Fatalf("ack=%s", ack.String())
	}
	recovery, _ := json.Marshal(map[string]any{"runtime": "opencode", "input": map[string]any{"tool": "bash", "sessionID": "ses_recovery", "callID": "call_recovery", "args": map[string]any{"command": "ktx read " + envelope.SourceID}}, "output": map[string]any{"output": original, "metadata": map[string]any{"exit": 0}}})
	hookOut.Reset()
	if _, err := hookLogic(bytes.NewReader(recovery), d, &hookOut, &hookErr); err != nil {
		t.Fatal(err)
	}
	var owner, cue, state string
	var exact bool
	if err := d.DB().QueryRow(`SELECT collection_id,cue_source_id,result_state,byte_exact FROM recovery_attempts`).Scan(&owner, &cue, &state, &exact); err != nil {
		t.Fatal(err)
	}
	if owner != interval.ID || cue != envelope.SourceID || state != "succeeded" || !exact {
		t.Fatalf("owner=%q cue=%q state=%q exact=%v", owner, cue, state, exact)
	}
	recovery, _ = json.Marshal(map[string]any{"runtime": "opencode", "input": map[string]any{"tool": "bash", "sessionID": "ses_recovery", "callID": "call_changed", "args": map[string]any{"command": "ktx read " + envelope.SourceID}}, "output": map[string]any{"output": original + "changed", "metadata": map[string]any{"exit": 0}}})
	if _, err := hookLogic(bytes.NewReader(recovery), d, &hookOut, &hookErr); err != nil {
		t.Fatal(err)
	}
	var linked, inexact int
	if err := d.DB().QueryRow(`SELECT count(*),sum(byte_exact=0) FROM recovery_attempts WHERE collection_id=? AND cue_source_id=?`, interval.ID, envelope.SourceID).Scan(&linked, &inexact); err != nil {
		t.Fatal(err)
	}
	if linked != 2 || inexact != 1 {
		t.Fatalf("linked attempts=%d inexact=%d, want one exact and one inexact", linked, inexact)
	}
}

func TestHook_FailureGate(t *testing.T) {
	d := hookTestDB(t)
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	hookWriteUserConfig(t, `[pipeline.default]
stages = ["head:3"]
`)

	payload := `{"id":"hookerraabxxxxxx","tool":"bash","input":"false","output":"Error: failed","content_hash":"","timestamp":"2026-07-01T12:00:00Z","is_error":true}`

	var stdout, stderr bytes.Buffer
	_, err := hookLogic(strings.NewReader(payload), d, &stdout, &stderr)
	if err != nil {
		t.Fatalf("hookLogic: %v", err)
	}

	if !strings.Contains(stderr.String(), "failure") {
		t.Errorf("stderr should contain failure warning: %q", stderr.String())
	}

	var env hookEnvelope
	if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
		t.Fatalf("parse envelope: %v\nstdout=%s", err, stdout.String())
	}
	if env.Output != "Error: failed" {
		t.Errorf("output = %q, want original (failure gate skips compression)", env.Output)
	}
	if env.CompressedID != nil {
		t.Errorf("compressed_id = %v, want null (failure gate, no compressed row)", env.CompressedID)
	}
	source, err := d.GetToolCall("hookerraabxxxxxx")
	if err != nil || source.Output != "Error: failed" {
		t.Fatalf("failure source = %#v, err=%v", source, err)
	}
}

func TestHook_MalformedJSON(t *testing.T) {
	d := hookTestDB(t)
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	var stdout, stderr bytes.Buffer
	_, err := hookLogic(strings.NewReader("not json"), d, &stdout, &stderr)
	if err == nil {
		t.Fatal("hookLogic succeeded; want usage error")
	}
	ktxErr, ok := err.(*Error)
	if !ok || ktxErr.Code != CodeUsage {
		t.Fatalf("error = %v, want usage error", err)
	}
}

func TestHook_MissingFields(t *testing.T) {
	d := hookTestDB(t)
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	for _, tc := range []struct {
		name    string
		payload string
		want    string
	}{
		{"missing tool", `{"id":"missingtoolxxxxx","output":"hi","timestamp":"2026-07-01T12:00:00Z"}`, "tool"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			_, err := hookLogic(strings.NewReader(tc.payload), d, &stdout, &stderr)
			if err == nil {
				t.Fatal("hookLogic succeeded; want usage error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestHook_GeneratesIDWhenEmpty(t *testing.T) {
	d := hookTestDB(t)
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	payload := `{"id":"","tool":"bash","input":"echo","output":"hello\n","content_hash":"","timestamp":"2026-07-01T12:00:00Z"}`

	var stdout, stderr bytes.Buffer
	result, err := hookLogic(strings.NewReader(payload), d, &stdout, &stderr)
	if err != nil {
		t.Fatalf("hookLogic: %v", err)
	}
	if result != nil {
		t.Errorf("result = %v, want nil", result)
	}

	var env hookEnvelope
	if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
		t.Fatalf("parse envelope: %v\nstdout=%s", err, stdout.String())
	}
	if !idPattern.MatchString(env.SourceID) {
		t.Errorf("source_id = %q, want 16-char lowercase alpha id", env.SourceID)
	}
	if env.SourceID == "" {
		t.Fatal("source_id is empty; want generated id")
	}

	persisted, err := d.GetToolCall(env.SourceID)
	if err != nil {
		t.Fatalf("GetToolCall: %v", err)
	}
	if persisted.Output != "hello\n" {
		t.Errorf("persisted output = %q, want %q", persisted.Output, "hello\n")
	}
}

func TestHookSessionAttributionUsesOnlyRecognizedCompleteSchemas(t *testing.T) {
	t.Run("recognized runtimes identify once and retain both sources", func(t *testing.T) {
		d := hookTestDB(t)
		hookChdirTemp(t)
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
		payloads := []string{
			`{"runtime":"opencode","input":{"tool":"bash","sessionID":"oc-session","callID":"oc-call","args":{"command":"true"}},"output":{"output":"ok"}}`,
			codexPayloadFor(t, "codex-session", "codex-call", "Bash", map[string]any{"command": "true"}, map[string]any{"aggregated_output": "ok"}),
		}
		for _, payload := range payloads {
			if _, err := hookLogic(strings.NewReader(payload), d, &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
				t.Fatal(err)
			}
		}
		sessions, err := d.ListSessions()
		if err != nil || len(sessions) != 1 {
			t.Fatalf("sessions = %#v, err = %v", sessions, err)
		}
		if sessions[0].Agent != "opencode" || sessions[0].AgentAttributionAuthority != dbpkg.AgentAttributionIdentified {
			t.Fatalf("mixed-runtime attribution = %#v", sessions[0])
		}
		if n := countRows(t, d, "tool_calls"); n != 2 {
			t.Fatalf("tool_calls = %d, want both runtime sources retained", n)
		}
	})

	for _, tc := range []struct {
		name    string
		payload string
	}{
		{"generic runtime text", `{"runtime":"other","tool":"bash","input":"true","output":"ok"}`},
		{"incomplete OpenCode schema", `{"runtime":"opencode","input":{"tool":"bash","args":{"command":"true"}},"output":{"output":"ok"}}`},
		{"incomplete Codex schema", codexPayloadFor(t, "", "", "Bash", map[string]any{"command": "true"}, map[string]any{"aggregated_output": "ok"})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := hookTestDB(t)
			hookChdirTemp(t)
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			if _, err := hookLogic(strings.NewReader(tc.payload), d, &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
				t.Fatal(err)
			}
			sessions, err := d.ListSessions()
			if err != nil || len(sessions) != 1 {
				t.Fatalf("sessions = %#v, err = %v", sessions, err)
			}
			if sessions[0].AgentAttributionAuthority != dbpkg.AgentAttributionUnknown {
				t.Fatalf("untrusted attribution = %#v", sessions[0])
			}
		})
	}
}

func TestHook_GeneratesTimestampWhenEmpty(t *testing.T) {
	d := hookTestDB(t)
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	payload := `{"id":"hooktsabxxxxxxxx","tool":"bash","input":"echo","output":"hello\n","content_hash":"","timestamp":""}`

	var stdout, stderr bytes.Buffer
	_, err := hookLogic(strings.NewReader(payload), d, &stdout, &stderr)
	if err != nil {
		t.Fatalf("hookLogic: %v", err)
	}

	var env hookEnvelope
	if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
		t.Fatalf("parse envelope: %v\nstdout=%s", err, stdout.String())
	}
	if env.SourceID != "hooktsabxxxxxxxx" {
		t.Errorf("source_id = %q, want hooktsabxxxxxxxx (caller-supplied)", env.SourceID)
	}

	persisted, err := d.GetToolCall("hooktsabxxxxxxxx")
	if err != nil {
		t.Fatalf("GetToolCall: %v", err)
	}
	if persisted.Timestamp == "" {
		t.Fatal("persisted timestamp is empty; want generated RFC3339Nano timestamp")
	}
	if _, err := time.Parse(time.RFC3339Nano, persisted.Timestamp); err != nil {
		t.Errorf("persisted timestamp = %q, not RFC3339Nano: %v", persisted.Timestamp, err)
	}
}

func TestHook_PopulatedFieldsUseCallerValues(t *testing.T) {
	d := hookTestDB(t)
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	payload := `{"id":"calleridbxxxxxxx","tool":"bash","input":"echo","output":"hello\n","content_hash":"","timestamp":"2026-07-01T12:00:00Z"}`

	var stdout, stderr bytes.Buffer
	_, err := hookLogic(strings.NewReader(payload), d, &stdout, &stderr)
	if err != nil {
		t.Fatalf("hookLogic: %v", err)
	}

	var env hookEnvelope
	if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
		t.Fatalf("parse envelope: %v\nstdout=%s", err, stdout.String())
	}
	if env.SourceID != "calleridbxxxxxxx" {
		t.Errorf("source_id = %q, want calleridbxxxxxxx (caller-supplied)", env.SourceID)
	}

	persisted, err := d.GetToolCall("calleridbxxxxxxx")
	if err != nil {
		t.Fatalf("GetToolCall: %v", err)
	}
	if persisted.Timestamp != "2026-07-01T12:00:00Z" {
		t.Errorf("persisted timestamp = %q, want caller-supplied 2026-07-01T12:00:00Z", persisted.Timestamp)
	}
}

func TestHook_Reversibility(t *testing.T) {
	d := hookTestDB(t)
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	// Footer off: short fixtures would trip the footer anti-worsening gate.
	hookWriteUserConfig(t, `[pipeline.default]
stages = ["head:2"]
recover_footer = false
`)

	payload := `{"id":"hookrevaabxxxxxx","tool":"bash","input":"echo","output":"line 1\nline 2\nline 3\nline 4\n","content_hash":"","timestamp":"2026-07-01T12:00:00Z"}`

	var stdout, stderr bytes.Buffer
	_, err := hookLogic(strings.NewReader(payload), d, &stdout, &stderr)
	if err != nil {
		t.Fatalf("hookLogic: %v", err)
	}

	var env hookEnvelope
	if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if env.CompressedID == nil {
		t.Fatal("compressed_id is null")
	}

	source, _ := d.GetToolCall("hookrevaabxxxxxx")
	if source.Output != "line 1\nline 2\nline 3\nline 4\n" {
		t.Errorf("original = %q, want full 4 lines", source.Output)
	}
}

func TestHook_NoInput(t *testing.T) {
	d := hookTestDB(t)
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	var stdout, stderr bytes.Buffer
	_, err := hookLogic(strings.NewReader(""), d, &stdout, &stderr)
	if err == nil {
		t.Fatal("hookLogic succeeded; want usage error for empty stdin")
	}
}

func TestCompressPipeline_Timeout(t *testing.T) {
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	hookWriteUserConfig(t, `[pipeline.default]
stages = ["slow"]
timeout = "10ms"
`)

	source := &dbpkg.ToolCall{
		ID:        "timeout01",
		Tool:      "bash",
		Output:    "line 1\nline 2\nline 3\n",
		Timestamp: "2026-07-01T12:00:00Z",
	}

	reg := pipeline.NewRegistry()
	reg.Register("slow", pipeline.StageFunc(func(input []byte) ([]byte, error) {
		time.Sleep(500 * time.Millisecond)
		return input, nil
	}))

	var stderr bytes.Buffer
	out, _, _, transformed, err := compressPipeline(source, reg, &stderr, true)
	if err != nil {
		t.Fatalf("compressPipeline: %v", err)
	}
	if transformed {
		t.Error("transformed = true; want false (timeout returns source unchanged)")
	}
	if out != source.Output {
		t.Errorf("output = %q; want %q (source unchanged on timeout)", out, source.Output)
	}
	if !strings.Contains(stderr.String(), "timeout") {
		t.Errorf("stderr should contain timeout warning: %q", stderr.String())
	}
}

func TestCompressPipeline_TimeoutNotHit(t *testing.T) {
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	hookWriteUserConfig(t, `[pipeline.default]
stages = ["fast"]
timeout = "5s"
`)

	source := &dbpkg.ToolCall{
		ID:        "timeout02",
		Tool:      "bash",
		Output:    "line 1\nline 2\nline 3\nline 4\nline 5\n",
		Timestamp: "2026-07-01T12:00:00Z",
	}

	reg := pipeline.NewRegistry()
	reg.Register("fast", pipeline.StageFunc(func(input []byte) ([]byte, error) {
		return []byte("line 1\nline 2\nline 3\n"), nil
	}))

	var stderr bytes.Buffer
	out, pj, _, transformed, err := compressPipeline(source, reg, &stderr, true)
	if err != nil {
		t.Fatalf("compressPipeline: %v", err)
	}
	if !transformed {
		t.Error("transformed = false; want true (pipeline should have run)")
	}
	if out != "line 1\nline 2\nline 3\n" {
		t.Errorf("output = %q; want 3 lines", out)
	}
	if strings.Contains(pj, `"stages":[]`) {
		t.Error("pipelineJSON has empty stages; want non-empty (stage ran)")
	}
	if strings.Contains(stderr.String(), "timeout") {
		t.Errorf("stderr should NOT contain timeout: %q", stderr.String())
	}
}

// The next four tests cover per-profile resolution of the pipeline
// timeout and recover_footer: a selected profile's own value is used,
// and when the profile omits the field the default profile's value is
// used. Each test routes a bash tool call to a named profile so the
// router selects it inside compressPipeline / hookLogic.

// TestCompressPipeline_PerProfileTimeout_ProfileOwnValue covers a
// selected profile with its own timeout: the resolved deadline is that
// profile's timeout (5ms), which fires against a 200ms slow stage. The
// default profile sets no timeout (effective 2s), which would not fire —
// so a fired timeout proves the routed profile's own value was used.
func TestCompressPipeline_PerProfileTimeout_ProfileOwnValue(t *testing.T) {
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	hookWriteUserConfig(t, `[pipeline.default]
stages = ["slow"]

[pipeline.fast]
stages = ["slow"]
timeout = "5ms"

[[route]]
tool = "bash"
profile = "fast"
`)

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	if got := config.ResolveTimeout(cfg, "fast"); got != 5*time.Millisecond {
		t.Fatalf("ResolveTimeout(fast) = %v, want 5ms (the fast profile's own timeout)", got)
	}
	// default sets no timeout; its effective deadline is the 2s const,
	// which would NOT fire against the 200ms slow stage below.
	if got := config.ResolveTimeout(cfg, "default"); got != config.DefaultPipelineTimeout {
		t.Fatalf("ResolveTimeout(default) = %v, want %v (default leaves timeout unset)", got, config.DefaultPipelineTimeout)
	}

	source := &dbpkg.ToolCall{
		ID:        "pp-timeout-own",
		Tool:      "bash",
		Output:    "line 1\nline 2\nline 3\n",
		Timestamp: "2026-07-01T12:00:00Z",
	}
	reg := pipeline.NewRegistry()
	reg.Register("slow", pipeline.StageFunc(func(input []byte) ([]byte, error) {
		time.Sleep(200 * time.Millisecond)
		return []byte("shrunk"), nil
	}))

	var stderr bytes.Buffer
	out, _, profileName, transformed, err := compressPipeline(source, reg, &stderr, true)
	if err != nil {
		t.Fatalf("compressPipeline: %v", err)
	}
	if profileName != "fast" {
		t.Errorf("profileName = %q, want fast (routed by tool match)", profileName)
	}
	if transformed {
		t.Error("transformed = true; want false (the fast profile's 5ms timeout fires before the 200ms stage)")
	}
	if out != source.Output {
		t.Errorf("output = %q; want %q (source unchanged on timeout)", out, source.Output)
	}
	if !strings.Contains(stderr.String(), "timeout") {
		t.Errorf("stderr should contain the timeout warning: %q", stderr.String())
	}
}

// TestCompressPipeline_PerProfileTimeout_InheritsDefault covers a selected
// profile WITHOUT its own timeout: the resolved deadline is the default
// profile's timeout (5ms), which fires against a slow stage on the routed
// profile. The routed profile sets no timeout, so the fired 5ms deadline
// must have come from the default profile.
func TestCompressPipeline_PerProfileTimeout_InheritsDefault(t *testing.T) {
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	hookWriteUserConfig(t, `[pipeline.default]
stages = ["slow"]
timeout = "5ms"

[pipeline.inherit]
stages = ["slow"]

[[route]]
tool = "bash"
profile = "inherit"
`)

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	// inherit sets no timeout → resolves to the default profile's 5ms.
	if got := config.ResolveTimeout(cfg, "inherit"); got != 5*time.Millisecond {
		t.Fatalf("ResolveTimeout(inherit) = %v, want 5ms (inherited from the default profile)", got)
	}

	source := &dbpkg.ToolCall{
		ID:        "pp-timeout-inherit",
		Tool:      "bash",
		Output:    "line 1\nline 2\nline 3\n",
		Timestamp: "2026-07-01T12:00:00Z",
	}
	reg := pipeline.NewRegistry()
	reg.Register("slow", pipeline.StageFunc(func(input []byte) ([]byte, error) {
		time.Sleep(200 * time.Millisecond)
		return []byte("shrunk"), nil
	}))

	var stderr bytes.Buffer
	out, _, profileName, transformed, err := compressPipeline(source, reg, &stderr, true)
	if err != nil {
		t.Fatalf("compressPipeline: %v", err)
	}
	if profileName != "inherit" {
		t.Errorf("profileName = %q, want inherit (routed by tool match)", profileName)
	}
	if transformed {
		t.Error("transformed = true; want false (the default profile's 5ms timeout fires before the 200ms stage)")
	}
	if out != source.Output {
		t.Errorf("output = %q; want %q (source unchanged on timeout)", out, source.Output)
	}
	if !strings.Contains(stderr.String(), "timeout") {
		t.Errorf("stderr should contain the timeout warning: %q", stderr.String())
	}
}

// TestHook_PerProfileRecoverFooter_ProfileOwnValue covers a selected
// profile with its own recover_footer setting: that profile's value
// overrides the default's. The default profile enables the footer, but a
// routed profile with recover_footer = false suppresses it (the
// agent-visible output is the compressed content with no recovery cue).
func TestHook_PerProfileRecoverFooter_ProfileOwnValue(t *testing.T) {
	d := hookTestDB(t)
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	hookWriteUserConfig(t, `[pipeline.default]
stages = ["head:3"]
recover_footer = true

[pipeline.silent]
stages = ["head:3"]
recover_footer = false

[[route]]
tool = "bash"
profile = "silent"
`)

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	if got := config.ResolveRecoverFooter(cfg, "silent"); got != false {
		t.Fatalf("ResolveRecoverFooter(silent) = %v, want false (the silent profile's own value)", got)
	}
	if got := config.ResolveRecoverFooter(cfg, "default"); got != true {
		t.Fatalf("ResolveRecoverFooter(default) = %v, want true (the default profile enables the footer)", got)
	}

	var sb strings.Builder
	for i := 0; i < 100; i++ {
		fmt.Fprintf(&sb, "line %d content here for padding\n", i)
	}
	payload := codexPayload(t, "pp-foot-own", "bash", sb.String())

	var stdout, stderr bytes.Buffer
	if _, err := hookLogic(strings.NewReader(payload), d, &stdout, &stderr); err != nil {
		t.Fatalf("hookLogic: %v (stderr=%q)", err, stderr.String())
	}

	var out codexHookOutput
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		t.Fatalf("parse codex output: %v\nstdout=%s", err, stdout.String())
	}
	if out.Decision != "block" {
		t.Errorf("decision = %q, want block (the pipeline transformed the output)", out.Decision)
	}
	if !strings.HasPrefix(out.Reason, "line 0") {
		t.Errorf("reason = %q, want the compressed content starting with line 0", out.Reason)
	}
	footerMarker := "\n[ktx]"
	if strings.Contains(out.Reason, footerMarker) {
		t.Errorf("reason should NOT contain a recovery footer (the silent profile sets recover_footer = false): %q", out.Reason)
	}
}

// TestHook_PerProfileRecoverFooter_InheritsDefault covers a selected
// profile WITHOUT its own recover_footer setting: the resolved value is
// the default profile's. The default profile enables the footer, and a
// routed profile that sets no recover_footer inherits that (the
// agent-visible output carries the recovery cue).
func TestHook_PerProfileRecoverFooter_InheritsDefault(t *testing.T) {
	d := hookTestDB(t)
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	hookWriteUserConfig(t, `[pipeline.default]
stages = ["head:3"]
recover_footer = true

[pipeline.inherit]
stages = ["head:3"]

[[route]]
tool = "bash"
profile = "inherit"
`)

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	// inherit sets no recover_footer → resolves to the default profile's true.
	if got := config.ResolveRecoverFooter(cfg, "inherit"); got != true {
		t.Fatalf("ResolveRecoverFooter(inherit) = %v, want true (inherited from the default profile)", got)
	}

	var sb strings.Builder
	for i := 0; i < 100; i++ {
		fmt.Fprintf(&sb, "line %d content here for padding\n", i)
	}
	payload := codexPayload(t, "pp-foot-inherit", "bash", sb.String())

	var stdout, stderr bytes.Buffer
	if _, err := hookLogic(strings.NewReader(payload), d, &stdout, &stderr); err != nil {
		t.Fatalf("hookLogic: %v (stderr=%q)", err, stderr.String())
	}

	var out codexHookOutput
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		t.Fatalf("parse codex output: %v\nstdout=%s", err, stdout.String())
	}
	if out.Decision != "block" {
		t.Errorf("decision = %q, want block (the pipeline transformed the output)", out.Decision)
	}
	footerMarker := "\n[ktx]"
	if !strings.Contains(out.Reason, footerMarker) {
		t.Errorf("reason should contain the recovery footer (the inherit profile inherits the default's recover_footer = true): %q", out.Reason)
	}
	if idx := strings.Index(out.Reason, footerMarker); idx <= 0 || !strings.HasPrefix(out.Reason, "line 0") {
		t.Errorf("footer must follow the compressed content, not precede it: %q", out.Reason)
	}
}

// TestHook_ConfigurableTimeout covers: a ktx.toml with
// [pipeline.default] timeout = "5ms" makes ResolveTimeout return 5ms for
// the default profile, which compressPipeline honours when on the
// critical path (a slow stage racing a 5ms timer fires the CONFIGURED
// timeout, not the 2s const default). compressPipeline resolves the
// per-profile deadline internally, so proving config→timeout→fire
// exercises the configurable-timeout contract end-to-end minus the
// envelope write.
func TestHook_ConfigurableTimeout(t *testing.T) {
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	hookWriteUserConfig(t, `[pipeline.default]
stages = ["slow"]
timeout = "5ms"
`)

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	if got := config.ResolveTimeout(cfg, "default"); got != 5*time.Millisecond {
		t.Fatalf("ResolveTimeout(default) = %v, want 5ms (configured, not the 2s default)", got)
	}

	source := &dbpkg.ToolCall{
		ID:        "hookcfg01",
		Tool:      "bash",
		Output:    "line 1\nline 2\nline 3\n",
		Timestamp: "2026-07-01T12:00:00Z",
	}
	reg := pipeline.NewRegistry()
	reg.Register("slow", pipeline.StageFunc(func(input []byte) ([]byte, error) {
		time.Sleep(200 * time.Millisecond)
		return []byte("shrunk"), nil
	}))

	var stderr bytes.Buffer
	out, _, _, transformed, err := compressPipeline(source, reg, &stderr, true)
	if err != nil {
		t.Fatalf("compressPipeline: %v", err)
	}
	if transformed {
		t.Error("transformed = true; want false (configured 5ms timeout fires before the 200ms stage)")
	}
	if out != source.Output {
		t.Errorf("output = %q; want %q (source unchanged on configured-timeout fire)", out, source.Output)
	}
	if !strings.Contains(stderr.String(), "timeout") {
		t.Errorf("stderr should contain timeout warning: %q", stderr.String())
	}
}

// TestHook_RealSessionEndToEnd covers the real-session path through the
// actual code the OpenCode plugin's tool.execute.after hook calls
// (hookLogic → DB → decompress). A live interactive OpenCode agent is
// not available in this build environment, but hookLogic IS the plugin's
// entry point, so this exercises the identical in-flight compression
// path a real session would take. Replay-ratio coverage lives in
// bench_test.go (TestRunBenchReplay_RealWorldPipeline).
func TestHook_RealSessionEndToEnd(t *testing.T) {
	// The real-world pipeline: strip ANSI, drop
	// debug noise, keep head+tail (errors at the bottom survive),
	// line-safe token truncation. recover_footer off so the envelope
	// output stays content-only for ratio/decompress assertions.
	const pipeline = `[pipeline.default]
stages = ["strip-ansi", "grep-v:^debug:", "keep-ends:50:20", "token-budget:2000"]
recover_footer = false
`
	// buildVerboseOutput constructs a build-log-style output: ANSI
	// codes, 100 debug lines (stripped by grep-v), compile lines, and a
	// fatal error at the bottom. Well over the 2000-token budget so
	// every stage does real work.
	buildVerboseOutput := func() string {
		var sb strings.Builder
		sb.WriteString("\x1b[31merror\x1b[0m: build started\n")
		for i := 0; i < 100; i++ {
			sb.WriteString("debug: tracing step ")
			sb.WriteString(itoa(i))
			sb.WriteByte('\n')
		}
		for i := 0; i < 40; i++ {
			sb.WriteString("compile: unit ")
			sb.WriteString(itoa(i))
			sb.WriteString(" ok\n")
		}
		sb.WriteString("\x1b[31mfatal\x1b[0m: linker error at end\n")
		return sb.String()
	}

	t.Run("verbose output → agent sees compressed; original in DB; decompress verbatim", func(t *testing.T) {
		d := hookTestDB(t)
		hookChdirTemp(t)
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
		hookWriteUserConfig(t, pipeline)

		original := buildVerboseOutput()
		tc := dbpkg.ToolCall{
			ID:        "eceacbxxxxxxxxxx",
			Tool:      "bash",
			Input:     "build",
			Output:    original,
			Timestamp: "2026-07-01T12:00:00Z",
		}
		payload, err := json.Marshal(tc)
		if err != nil {
			t.Fatalf("marshal tool_call: %v", err)
		}

		var stdout, stderr bytes.Buffer
		if _, err := hookLogic(strings.NewReader(string(payload)), d, &stdout, &stderr); err != nil {
			t.Fatalf("hookLogic: %v (stderr=%q)", err, stderr.String())
		}

		var env hookEnvelope
		if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
			t.Fatalf("parse envelope: %v\nstdout=%s", err, stdout.String())
		}

		// The agent saw compressed output (fewer bytes than original).
		if len(env.Output) >= len(original) {
			t.Errorf("compressed output (%d) not smaller than original (%d); the pipeline should shrink a verbose build log",
				len(env.Output), len(original))
		}
		// A compressed row was created (the pipeline helped).
		if env.CompressedID == nil {
			t.Fatal("compressed_id = null; want a compressed row id (pipeline transformed)")
		}
		// No ANSI codes leaked into the agent's context.
		if strings.Contains(env.Output, "\x1b[") {
			t.Errorf("compressed output still contains ANSI escape codes (strip-ansi should have removed them)")
		}
		// No debug noise leaked (grep-v).
		if strings.Contains(env.Output, "debug:") {
			t.Errorf("compressed output still contains debug: lines (grep-v should have stripped them)")
		}
		// The bottom-of-log error survived (keep-ends preserves the tail).
		if !strings.Contains(env.Output, "linker error") {
			t.Errorf("compressed output lost the bottom-of-log error (keep-ends should preserve the tail)")
		}

		// The original is in the DB verbatim (reversibility).
		comp, err := d.GetCompressed(*env.CompressedID)
		if err != nil {
			t.Fatalf("GetCompressed(%q): %v", *env.CompressedID, err)
		}
		sourceOutput, err := d.GetSourceOutput(comp.SourceID)
		if err != nil {
			t.Fatalf("GetSourceOutput(%q): %v", comp.SourceID, err)
		}
		if sourceOutput != original {
			t.Errorf("decompress(source) = %q, want original verbatim (reversibility)", sourceOutput)
		}
		// The persisted source equals the input (append-only).
		source, err := d.GetToolCall("eceacbxxxxxxxxxx")
		if err != nil {
			t.Fatalf("GetToolCall: %v", err)
		}
		if source.Output != original {
			t.Errorf("persisted source = %q, want original", source.Output)
		}
	})

	t.Run("short input → anti-worsening gate returns original, compressed_id=null", func(t *testing.T) {
		d := hookTestDB(t)
		hookChdirTemp(t)
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
		hookWriteUserConfig(t, pipeline)

		// A short input: the pipeline cannot shrink it (strip-ansi is a
		// no-op, grep-v keeps all, keep-ends keeps all, token-budget is
		// under budget). The anti-worsening gate fires (result not
		// smaller than input) → no compressed row.
		short := "all good: one line, no noise\n"
		tc := dbpkg.ToolCall{
			ID:        "eceacdxxxxxxxxxx",
			Tool:      "bash",
			Input:     "echo",
			Output:    short,
			Timestamp: "2026-07-01T12:00:00Z",
		}
		payload, _ := json.Marshal(tc)

		var stdout, stderr bytes.Buffer
		if _, err := hookLogic(strings.NewReader(string(payload)), d, &stdout, &stderr); err != nil {
			t.Fatalf("hookLogic: %v (stderr=%q)", err, stderr.String())
		}
		var env hookEnvelope
		if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if env.Output != short {
			t.Errorf("output = %q, want %q (anti-worsening gate returns original on short input)", env.Output, short)
		}
		if env.CompressedID != nil {
			t.Errorf("compressed_id = %v, want null (gate fired; no compressed row)", env.CompressedID)
		}
	})

	t.Run("is_error=true → failure gate returns original unchanged", func(t *testing.T) {
		d := hookTestDB(t)
		hookChdirTemp(t)
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
		hookWriteUserConfig(t, pipeline)

		errOutput := "\x1b[31mError: build failed with 47 errors\x1b[0m\nsee log for details\n"
		isErr := true
		tc := dbpkg.ToolCall{
			ID:        "eceacexxxxxxxxxx",
			Tool:      "bash",
			Input:     "make",
			Output:    errOutput,
			Timestamp: "2026-07-01T12:00:00Z",
			IsError:   &isErr,
		}
		payload, _ := json.Marshal(tc)

		var stdout, stderr bytes.Buffer
		if _, err := hookLogic(strings.NewReader(string(payload)), d, &stdout, &stderr); err != nil {
			t.Fatalf("hookLogic: %v (stderr=%q)", err, stderr.String())
		}
		var env hookEnvelope
		if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		// The agent sees the ORIGINAL error output unchanged
		// (the failure gate skips compression so the full error reaches the
		// agent). Note: the original includes the ANSI codes — they are
		// NOT stripped because compression did not run.
		if env.Output != errOutput {
			t.Errorf("output = %q, want %q (failure gate: original error unchanged)", env.Output, errOutput)
		}
		if env.CompressedID != nil {
			t.Errorf("compressed_id = %v, want null (failure gate; no compression attempted)", env.CompressedID)
		}
		if !strings.Contains(stderr.String(), "failure") {
			t.Errorf("stderr should note the failure-skipped warning: %q", stderr.String())
		}
	})
}

func TestHook_OpenCode_RawCallbackExtracted(t *testing.T) {
	d := hookTestDB(t)
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	// runtime="opencode" with raw callback input (tool + args object)
	// and raw callback output (object with output field). The input lacks
	// the native sessionID/callID schema, so the hook assigns a fresh
	// NanoID — eligibility is provenance-driven, not text-driven.
	payload := `{"runtime":"opencode","id":"ocext001","timestamp":"2026-07-11T12:00:00Z","input":{"tool":"bash","args":{"command":"echo hello"}},"output":{"output":"hello\nline 2\nline 3\nline 4\nline 5\n"}}`

	var stdout, stderr bytes.Buffer
	_, err := hookLogic(strings.NewReader(payload), d, &stdout, &stderr)
	if err != nil {
		t.Fatalf("hookLogic: %v", err)
	}

	var env hookEnvelope
	if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
		t.Fatalf("parse envelope: %v\nstdout=%s", err, stdout.String())
	}
	if env.SourceID == "ocext001" {
		t.Errorf("source_id = caller-supplied %q, want fresh NanoID (no native schema)", env.SourceID)
	}
	if !idPattern.MatchString(env.SourceID) {
		t.Errorf("source_id = %q, want 16-char lowercase id", env.SourceID)
	}

	persisted, err := d.GetToolCall(env.SourceID)
	if err != nil {
		t.Fatalf("GetToolCall: %v", err)
	}
	if persisted.Tool != "bash" {
		t.Errorf("persisted tool = %q, want bash", persisted.Tool)
	}
	if !strings.Contains(persisted.Input, "echo hello") {
		t.Errorf("persisted input = %q, want stringified args containing echo hello", persisted.Input)
	}
	if persisted.Output != "hello\nline 2\nline 3\nline 4\nline 5\n" {
		t.Errorf("persisted output = %q, want extracted output field", persisted.Output)
	}
	if persisted.Runtime == nil || *persisted.Runtime != "opencode" {
		t.Errorf("persisted runtime = %v, want &opencode", persisted.Runtime)
	}
}

func TestHook_OpenCode_BareStringOutput(t *testing.T) {
	d := hookTestDB(t)
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	// runtime="opencode" with output as a bare string (not an object).
	payload := `{"runtime":"opencode","id":"ocext002","timestamp":"2026-07-11T12:00:00Z","input":{"tool":"bash","args":{"command":"echo hi"}},"output":"bare string output"}`

	var stdout, stderr bytes.Buffer
	_, err := hookLogic(strings.NewReader(payload), d, &stdout, &stderr)
	if err != nil {
		t.Fatalf("hookLogic: %v", err)
	}

	var env hookEnvelope
	_ = json.Unmarshal(stdout.Bytes(), &env)
	persisted, err := d.GetToolCall(env.SourceID)
	if err != nil {
		t.Fatalf("GetToolCall: %v", err)
	}
	if persisted.Output != "bare string output" {
		t.Errorf("persisted output = %q, want bare string output", persisted.Output)
	}
}

func TestHook_OpenCode_ObjectWithoutOutputField(t *testing.T) {
	d := hookTestDB(t)
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	// runtime="opencode" with output as an object without an output
	// field. The persisted output is the stringified object (fallback).
	payload := `{"runtime":"opencode","id":"ocext003","timestamp":"2026-07-11T12:00:00Z","input":{"tool":"bash","args":{}},"output":{"foo":"bar"}}`

	var stdout, stderr bytes.Buffer
	_, err := hookLogic(strings.NewReader(payload), d, &stdout, &stderr)
	if err != nil {
		t.Fatalf("hookLogic: %v", err)
	}

	var env hookEnvelope
	_ = json.Unmarshal(stdout.Bytes(), &env)
	persisted, err := d.GetToolCall(env.SourceID)
	if err != nil {
		t.Fatalf("GetToolCall: %v", err)
	}
	if !strings.Contains(persisted.Output, "foo") || !strings.Contains(persisted.Output, "bar") {
		t.Errorf("persisted output = %q, want stringified object containing foo and bar", persisted.Output)
	}
}

func TestHook_OpenCode_NoToolName(t *testing.T) {
	d := hookTestDB(t)
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	// runtime="opencode" with input that has no tool name. The
	// persisted tool is "unknown" (fallback).
	payload := `{"runtime":"opencode","id":"ocext004","timestamp":"2026-07-11T12:00:00Z","input":{"args":{"command":"echo"}},"output":"hello"}`

	var stdout, stderr bytes.Buffer
	_, err := hookLogic(strings.NewReader(payload), d, &stdout, &stderr)
	if err != nil {
		t.Fatalf("hookLogic: %v", err)
	}

	var env hookEnvelope
	_ = json.Unmarshal(stdout.Bytes(), &env)
	persisted, err := d.GetToolCall(env.SourceID)
	if err != nil {
		t.Fatalf("GetToolCall: %v", err)
	}
	if persisted.Tool != "unknown" {
		t.Errorf("persisted tool = %q, want unknown (fallback)", persisted.Tool)
	}
}

func TestHook_NoRuntime_FlatDeserialisation(t *testing.T) {
	d := hookTestDB(t)
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	// No runtime field: flat tool_call shape, backward compatible.
	payload := `{"id":"ocextaafxxxxxxxx","tool":"bash","input":"echo hello","output":"hello\n","content_hash":"","timestamp":"2026-07-11T12:00:00Z"}`

	var stdout, stderr bytes.Buffer
	_, err := hookLogic(strings.NewReader(payload), d, &stdout, &stderr)
	if err != nil {
		t.Fatalf("hookLogic: %v", err)
	}

	persisted, err := d.GetToolCall("ocextaafxxxxxxxx")
	if err != nil {
		t.Fatalf("GetToolCall: %v", err)
	}
	if persisted.Tool != "bash" {
		t.Errorf("persisted tool = %q, want bash (flat deserialisation)", persisted.Tool)
	}
	if persisted.Input != "echo hello" {
		t.Errorf("persisted input = %q, want echo hello (flat string, not stringified args)", persisted.Input)
	}
	if persisted.Output != "hello\n" {
		t.Errorf("persisted output = %q, want hello\\n", persisted.Output)
	}
	if persisted.Runtime != nil {
		t.Errorf("persisted runtime = %v, want nil (no runtime in flat payload)", persisted.Runtime)
	}
}

func TestHook_UnrecognisedRuntime_FlatDeserialisation(t *testing.T) {
	d := hookTestDB(t)
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	// Unrecognised runtime value: falls back to flat tool_call
	// deserialisation (backward compatible).
	payload := `{"runtime":"cli-tool","id":"ocextaagxxxxxxxx","tool":"bash","input":"echo hello","output":"hello\n","timestamp":"2026-07-11T12:00:00Z"}`

	var stdout, stderr bytes.Buffer
	_, err := hookLogic(strings.NewReader(payload), d, &stdout, &stderr)
	if err != nil {
		t.Fatalf("hookLogic: %v", err)
	}

	persisted, err := d.GetToolCall("ocextaagxxxxxxxx")
	if err != nil {
		t.Fatalf("GetToolCall: %v", err)
	}
	if persisted.Tool != "bash" {
		t.Errorf("persisted tool = %q, want bash (flat deserialisation)", persisted.Tool)
	}
	if persisted.Input != "echo hello" {
		t.Errorf("persisted input = %q, want echo hello (flat string, not stringified args)", persisted.Input)
	}
	if persisted.Output != "hello\n" {
		t.Errorf("persisted output = %q, want hello\\n", persisted.Output)
	}
	if persisted.Runtime == nil || *persisted.Runtime != "cli-tool" {
		t.Errorf("persisted runtime = %v, want &cli-tool (preserved from flat payload)", persisted.Runtime)
	}
}

func TestHook_Codex_ObjectWithAggregatedOutput(t *testing.T) {
	d := hookTestDB(t)
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	// Codex PostToolUse payload with object tool_response containing
	// aggregated_output. Extracts correctly, runtime="codex".
	payload := codexPayloadFor(t, "some-codex-uuid", "call_abc123", "Bash", map[string]any{"command": "ls -la"}, map[string]any{
		"aggregated_output": "file1\nfile2",
		"exit_code":         9,
		"is_error":          true,
		"status":            "failed",
		"success":           false,
	})

	var stdout, stderr bytes.Buffer
	_, err := hookLogic(strings.NewReader(payload), d, &stdout, &stderr)
	if err != nil {
		t.Fatalf("hookLogic: %v", err)
	}

	var out codexHookOutput
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		t.Fatalf("parse codex output: %v\nstdout=%s", err, stdout.String())
	}
	if out.Decision != "" || out.Reason != "" {
		t.Errorf("codex output = {decision:%q reason:%q}, want {} (passthrough, no pipeline)", out.Decision, out.Reason)
	}

	persisted, err := d.GetToolCall(mustCodexID(t, "some-codex-uuid", "call_abc123"))
	if err != nil {
		t.Fatalf("GetToolCall: %v", err)
	}
	if persisted.Tool != "Bash" {
		t.Errorf("persisted tool = %q, want Bash", persisted.Tool)
	}
	if !strings.Contains(persisted.Input, "ls -la") {
		t.Errorf("persisted input = %q, want stringified tool_input containing ls -la", persisted.Input)
	}
	if persisted.Output != "file1\nfile2" {
		t.Errorf("persisted output = %q, want file1\\nfile2 (aggregated_output)", persisted.Output)
	}
	if persisted.Runtime == nil || *persisted.Runtime != "codex" {
		t.Errorf("persisted runtime = %v, want &codex", persisted.Runtime)
	}
	if persisted.IsError == nil || *persisted.IsError {
		t.Errorf("persisted is_error = %v, want explicit success despite misleading nested fields", persisted.IsError)
	}
	if persisted.ExitCode != nil {
		t.Errorf("persisted exit_code = %v, want nil (nested response is not outcome evidence)", persisted.ExitCode)
	}
	if persisted.SessionID == "some-codex-uuid" {
		t.Errorf("persisted session_id = %q, should not use Codex session_id (ppid resolution instead)", persisted.SessionID)
	}
}

func TestHook_Codex_BareStringOutput(t *testing.T) {
	d := hookTestDB(t)
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	// Codex PostToolUse with bare string tool_response. Output
	// is the bare string.
	payload := codexPayloadFor(t, "codex-test-session", "codex002", "Bash", map[string]any{"command": "echo hi"}, "bare string output")

	var stdout, stderr bytes.Buffer
	_, err := hookLogic(strings.NewReader(payload), d, &stdout, &stderr)
	if err != nil {
		t.Fatalf("hookLogic: %v", err)
	}

	persisted, err := d.GetToolCall(mustCodexID(t, "codex-test-session", "codex002"))
	if err != nil {
		t.Fatalf("GetToolCall: %v", err)
	}
	if persisted.Output != "bare string output" {
		t.Errorf("persisted output = %q, want bare string output", persisted.Output)
	}
	if persisted.IsError == nil || *persisted.IsError {
		t.Errorf("persisted is_error = %v, want explicit success with no nested outcome-looking fields", persisted.IsError)
	}
}

func TestHook_Codex_ObjectWithoutRecognisedField(t *testing.T) {
	d := hookTestDB(t)
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	// Codex PostToolUse with object tool_response without
	// aggregated_output, output, or text. Stringified fallback.
	payload := codexPayloadFor(t, "codex-test-session", "codex003", "Bash", map[string]any{}, map[string]any{"foo": "bar"})

	var stdout, stderr bytes.Buffer
	_, err := hookLogic(strings.NewReader(payload), d, &stdout, &stderr)
	if err != nil {
		t.Fatalf("hookLogic: %v", err)
	}

	persisted, err := d.GetToolCall(mustCodexID(t, "codex-test-session", "codex003"))
	if err != nil {
		t.Fatalf("GetToolCall: %v", err)
	}
	if !strings.Contains(persisted.Output, "foo") || !strings.Contains(persisted.Output, "bar") {
		t.Errorf("persisted output = %q, want stringified object containing foo and bar", persisted.Output)
	}
}

func TestHook_Codex_EmptySchemaStringIsSuccess(t *testing.T) {
	d := hookTestDB(t)
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	payload := codexPayloadFor(t, "empty-model-session", "empty-model-call", "Bash", map[string]any{"command": "echo"}, "hello")
	var event map[string]any
	if err := json.Unmarshal([]byte(payload), &event); err != nil {
		t.Fatal(err)
	}
	event["model"] = ""
	body, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if _, err := hookLogic(bytes.NewReader(body), d, &stdout, &stderr); err != nil {
		t.Fatalf("hookLogic: %v (stderr=%q)", err, stderr.String())
	}

	persisted, err := d.GetToolCall(mustCodexID(t, "empty-model-session", "empty-model-call"))
	if err != nil {
		t.Fatal(err)
	}
	if persisted.IsError == nil || *persisted.IsError {
		t.Errorf("persisted is_error = %v, want explicit success for schema-valid empty model", persisted.IsError)
	}
}

func TestHook_Codex_NoToolName(t *testing.T) {
	d := hookTestDB(t)
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	// A PostToolUse-shaped payload missing required tool_name keeps output
	// extraction compatibility, but is not trusted as native success evidence.
	payload := `{"cwd":"/tmp/project","hook_event_name":"PostToolUse","model":"gpt-5","permission_mode":"default","session_id":"codex-test-session","tool_input":{"command":"echo"},"tool_response":"hello","tool_use_id":"codex004","transcript_path":null,"turn_id":"turn-codex004"}`

	var stdout, stderr bytes.Buffer
	_, err := hookLogic(strings.NewReader(payload), d, &stdout, &stderr)
	if err != nil {
		t.Fatalf("hookLogic: %v", err)
	}

	_, ids, err := d.SampleIDs(1)
	if err != nil || len(ids) != 1 {
		t.Fatalf("SampleIDs: ids=%v err=%v", ids, err)
	}
	persisted, err := d.GetToolCall(ids[0])
	if err != nil {
		t.Fatalf("GetToolCall: %v", err)
	}
	if persisted.Tool != "unknown" {
		t.Errorf("persisted tool = %q, want unknown (fallback)", persisted.Tool)
	}
	if persisted.IsError != nil {
		t.Errorf("persisted is_error = %v, want unknown for nonconforming payload", persisted.IsError)
	}
	if ids[0] == mustCodexID(t, "codex-test-session", "codex004") {
		t.Errorf("nonconforming payload used trusted deterministic identity %q", ids[0])
	}
}

func TestHook_Codex_WithoutUsableTupleGeneratesFreshIDs(t *testing.T) {
	d := hookTestDB(t)
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	// Codex PostToolUse without tool_use_id. ID is generated
	// (16-char lowercase alpha).
	payload := `{"cwd":"/tmp/project","hook_event_name":"PostToolUse","model":"gpt-5","permission_mode":"default","session_id":"codex-test-session","tool_input":{"command":"echo"},"tool_name":"Bash","tool_response":"hello","transcript_path":null,"turn_id":"turn-missing-id"}`

	for i := 0; i < 2; i++ {
		var stdout, stderr bytes.Buffer
		_, err := hookLogic(strings.NewReader(payload), d, &stdout, &stderr)
		if err != nil {
			t.Fatalf("hookLogic delivery %d: %v", i, err)
		}

		var out codexHookOutput
		if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
			t.Fatalf("parse codex output: %v\nstdout=%s", err, stdout.String())
		}
		if out.Decision != "" || out.Reason != "" {
			t.Errorf("codex output = {decision:%q reason:%q}, want {} (passthrough)", out.Decision, out.Reason)
		}
	}
	_, ids, err := d.SampleIDs(2)
	if err != nil {
		t.Fatalf("SampleIDs: %v", err)
	}
	if len(ids) != 2 {
		t.Fatalf("SampleIDs returned %d tool_call ids, want 2 (fresh ID per unusable tuple)", len(ids))
	}
	for _, id := range ids {
		if !idPattern.MatchString(id) {
			t.Errorf("generated source_id = %q, want 16-char lowercase alpha", id)
		}
	}
	rows, err := d.DB().Query(`SELECT is_error FROM tool_calls`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var isError any
		if err := rows.Scan(&isError); err != nil {
			t.Fatal(err)
		}
		if isError != nil {
			t.Errorf("nonconforming payload is_error = %v, want unknown", isError)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if ids[0] == ids[1] {
		t.Errorf("unusable tuples collapsed to shared id %q", ids[0])
	}
}

func TestHook_Codex_EmptyIdentityStringsAreSuccessfulButFresh(t *testing.T) {
	d := hookTestDB(t)
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	payload := codexPayloadFor(t, "valid-session", "valid-call", "Bash", map[string]any{"command": "echo"}, "hello")
	var event map[string]any
	if err := json.Unmarshal([]byte(payload), &event); err != nil {
		t.Fatal(err)
	}
	event["session_id"] = ""
	event["tool_use_id"] = ""
	body, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		var stdout, stderr bytes.Buffer
		if _, err := hookLogic(bytes.NewReader(body), d, &stdout, &stderr); err != nil {
			t.Fatalf("delivery %d: %v (stderr=%q)", i, err, stderr.String())
		}
	}

	_, ids, err := d.SampleIDs(2)
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 2 || ids[0] == ids[1] {
		t.Fatalf("source ids = %v, want two fresh identities", ids)
	}
	for _, id := range ids {
		persisted, err := d.GetToolCall(id)
		if err != nil {
			t.Fatal(err)
		}
		if persisted.IsError == nil || *persisted.IsError {
			t.Errorf("source %q is_error = %v, want event-level success", id, persisted.IsError)
		}
	}
}

func TestHook_Codex_BackwardCompat_OpenCode(t *testing.T) {
	d := hookTestDB(t)
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	// OpenCode payload (runtime="opencode") uses OpenCode path
	// (backward compat). The input lacks sessionID/callID, so identity
	// is a fresh NanoID — but extraction still produces the correct
	// tool/output/runtime.
	payload := `{"runtime":"opencode","id":"occompat01","timestamp":"2026-07-11T12:00:00Z","input":{"tool":"bash","args":{"command":"echo hi"}},"output":{"output":"result"}}`

	var stdout, stderr bytes.Buffer
	_, err := hookLogic(strings.NewReader(payload), d, &stdout, &stderr)
	if err != nil {
		t.Fatalf("hookLogic: %v", err)
	}

	var env hookEnvelope
	_ = json.Unmarshal(stdout.Bytes(), &env)
	persisted, err := d.GetToolCall(env.SourceID)
	if err != nil {
		t.Fatalf("GetToolCall: %v", err)
	}
	if persisted.Tool != "bash" {
		t.Errorf("persisted tool = %q, want bash (OpenCode path)", persisted.Tool)
	}
	if persisted.Output != "result" {
		t.Errorf("persisted output = %q, want result (OpenCode extraction)", persisted.Output)
	}
	if persisted.Runtime == nil || *persisted.Runtime != "opencode" {
		t.Errorf("persisted runtime = %v, want &opencode", persisted.Runtime)
	}
}

func TestHook_Codex_BackwardCompat_Flat(t *testing.T) {
	d := hookTestDB(t)
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	// Flat tool_call payload (no hook_event_name, no runtime)
	// uses flat deserialisation (backward compat).
	payload := `{"id":"flatcompatabxxxx","tool":"bash","input":"echo hello","output":"hello\n","content_hash":"","timestamp":"2026-07-11T12:00:00Z"}`

	var stdout, stderr bytes.Buffer
	_, err := hookLogic(strings.NewReader(payload), d, &stdout, &stderr)
	if err != nil {
		t.Fatalf("hookLogic: %v", err)
	}

	persisted, err := d.GetToolCall("flatcompatabxxxx")
	if err != nil {
		t.Fatalf("GetToolCall: %v", err)
	}
	if persisted.Tool != "bash" {
		t.Errorf("persisted tool = %q, want bash (flat deserialisation)", persisted.Tool)
	}
	if persisted.Input != "echo hello" {
		t.Errorf("persisted input = %q, want echo hello (flat string)", persisted.Input)
	}
	if persisted.Output != "hello\n" {
		t.Errorf("persisted output = %q, want hello\\n", persisted.Output)
	}
	if persisted.Runtime != nil {
		t.Errorf("persisted runtime = %v, want nil (no runtime in flat payload)", persisted.Runtime)
	}
}

// countRows returns the row count for table in d. It fails the test on
// any query error so rejection assertions surface unexpected writes.
func countRows(t *testing.T, d *dbpkg.DB, table string) int {
	t.Helper()
	var n int
	if err := d.DB().QueryRow(fmt.Sprintf(`SELECT count(*) FROM %s`, table)).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

// assertNoEvidenceWritten fails the test when a rejected payload has
// left any source row, session roll-up, or compressed artifact behind.
func assertNoEvidenceWritten(t *testing.T, d *dbpkg.DB) {
	t.Helper()
	for _, table := range []string{"tool_calls", "sessions", "compressed"} {
		if n := countRows(t, d, table); n != 0 {
			t.Errorf("table %s has %d rows after rejection; want 0 (no source, roll-up, or compressed evidence)", table, n)
		}
	}
}

// TestHook_Codex_RejectsUnsupportedEventName verifies the trust
// boundary: only the exact hook_event_name "PostToolUse" may enter
// trusted Codex parsing/provenance and deterministic identity. Two
// distinct unsupported non-empty event names are rejected before
// persistence with an actionable error, and nothing is written.
func TestHook_Codex_RejectsUnsupportedEventName(t *testing.T) {
	for _, ev := range []string{"PreToolUse", "SessionStart"} {
		t.Run(ev, func(t *testing.T) {
			d := hookTestDB(t)
			hookChdirTemp(t)
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			hookWriteUserConfig(t, `[pipeline.default]
stages = ["head:3"]
`)
			original := strings.Repeat("alpha beta gamma delta epsilon zeta eta theta\n", 50)
			payload := fmt.Sprintf(
				`{"hook_event_name":%q,"tool_name":"Bash","tool_input":{"command":"echo"},"tool_response":{"aggregated_output":%q},"tool_use_id":"unsupported-rt","session_id":"unsupported-session"}`,
				ev, original,
			)

			var stdout, stderr bytes.Buffer
			_, err := hookLogic(strings.NewReader(payload), d, &stdout, &stderr)
			if err == nil {
				t.Fatalf("hookLogic succeeded for unsupported hook_event_name %q; want usage error", ev)
			}
			ktxErr, ok := err.(*Error)
			if !ok || ktxErr.Code != CodeUsage {
				t.Fatalf("error = %v (code %v), want *Error with CodeUsage", err, ktxErr)
			}
			if !strings.Contains(ktxErr.Message, ev) {
				t.Errorf("error message = %q, want it to name the unsupported value %q", ktxErr.Message, ev)
			}
			if !strings.Contains(ktxErr.Message, "PostToolUse") {
				t.Errorf("error message = %q, want it to state the valid value PostToolUse", ktxErr.Message)
			}
			if !strings.Contains(ktxErr.Message, "omit hook_event_name") {
				t.Errorf("error message = %q, want a correction that mentions omitting hook_event_name", ktxErr.Message)
			}
			// Structured correction fields for machine consumers.
			vals, _ := ktxErr.Extra["valid_values"].([]string)
			if len(vals) != 1 || vals[0] != "PostToolUse" {
				t.Errorf("valid_values = %v, want [PostToolUse]", ktxErr.Extra["valid_values"])
			}
			if _, ok := ktxErr.Extra["valid_examples"]; !ok {
				t.Errorf("error envelope missing valid_examples correction")
			}

			// No envelope written on rejection.
			if stdout.Len() != 0 {
				t.Errorf("stdout = %q, want empty (no envelope on rejection)", stdout.String())
			}
			// Fail before side effects: no source, roll-up, or compressed evidence.
			assertNoEvidenceWritten(t, d)
		})
	}
}

// TestHook_Codex_RejectsUnsupportedEventName_NoPipeline repeats the
// rejection guard without a configured pipeline, proving the boundary
// fires during event dispatch — before the pipeline or persistence
// runs — and writes no evidence.
func TestHook_Codex_RejectsUnsupportedEventName_NoPipeline(t *testing.T) {
	d := hookTestDB(t)
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	payload := `{"hook_event_name":"Stop","tool_name":"Bash","tool_input":{"command":"echo"},"tool_response":"hi","tool_use_id":"stop-rt","session_id":"stop-session"}`

	var stdout, stderr bytes.Buffer
	_, err := hookLogic(strings.NewReader(payload), d, &stdout, &stderr)
	if err == nil {
		t.Fatal("hookLogic succeeded for hook_event_name \"Stop\"; want usage error")
	}
	ktxErr, ok := err.(*Error)
	if !ok || ktxErr.Code != CodeUsage {
		t.Fatalf("error = %v, want *Error with CodeUsage", err)
	}
	if !strings.Contains(ktxErr.Message, "Stop") || !strings.Contains(ktxErr.Message, "PostToolUse") {
		t.Errorf("error message = %q, want unsupported value named plus valid PostToolUse", ktxErr.Message)
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout = %q, want empty", stdout.String())
	}
	assertNoEvidenceWritten(t, d)
}

// TestHook_Codex_EmptyEventNameFallsBack confirms an explicitly empty
// hook_event_name is treated like an absent one: the payload falls
// back to OpenCode/flat deserialisation rather than being rejected.
// This guards the absent/empty-vs-unsupported distinction.
func TestHook_Codex_EmptyEventNameFallsBack(t *testing.T) {
	d := hookTestDB(t)
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	// Flat tool_call shape with an explicit empty hook_event_name.
	payload := `{"hook_event_name":"","id":"emptyevabxxxxxxx","tool":"bash","input":"echo hi","output":"hello\n","timestamp":"2026-07-16T12:00:00Z"}`

	var stdout, stderr bytes.Buffer
	_, err := hookLogic(strings.NewReader(payload), d, &stdout, &stderr)
	if err != nil {
		t.Fatalf("hookLogic: %v (empty hook_event_name should fall back to flat, not error)", err)
	}

	persisted, err := d.GetToolCall("emptyevabxxxxxxx")
	if err != nil {
		t.Fatalf("GetToolCall: %v", err)
	}
	if persisted.Tool != "bash" {
		t.Errorf("persisted tool = %q, want bash (flat fallback)", persisted.Tool)
	}
	if persisted.Output != "hello\n" {
		t.Errorf("persisted output = %q, want hello\\n (flat fallback)", persisted.Output)
	}
	if persisted.Runtime != nil {
		t.Errorf("persisted runtime = %v, want nil (flat path, not codex)", persisted.Runtime)
	}
}

// TestHook_Codex_ExactAcceptedEventUnchanged is the acceptance
// regression for the exact PostToolUse event: deterministic identity,
// idempotent retry, and the Codex output contract behave exactly as
// before the trust-boundary tightening.
func TestHook_Codex_ExactAcceptedEventUnchanged(t *testing.T) {
	d := hookTestDB(t)
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	original := strings.Repeat("one two three four five six seven eight nine ten\n", 80)
	payload := codexPayload(t, "exact-accepted-rt", "Bash", original)

	// Two exact retries converge on one source row with a stable id.
	for i := 0; i < 2; i++ {
		var stdout, stderr bytes.Buffer
		if _, err := hookLogic(strings.NewReader(payload), d, &stdout, &stderr); err != nil {
			t.Fatalf("delivery %d: %v (stderr=%q)", i, err, stderr.String())
		}
		var out codexHookOutput
		if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
			t.Fatalf("parse codex output: %v\nstdout=%s", err, stdout.String())
		}
		// No pipeline configured: passthrough {} contract is unchanged.
		if out.Decision != "" || out.Reason != "" {
			t.Errorf("delivery %d codex output = {decision:%q reason:%q}, want {} (passthrough)", i, out.Decision, out.Reason)
		}
	}

	sourceID := mustCodexID(t, "codex-test-session", "exact-accepted-rt")
	if !idPattern.MatchString(sourceID) {
		t.Fatalf("source id = %q, want canonical id", sourceID)
	}
	if _, err := d.GetToolCall(sourceID); err != nil {
		t.Fatalf("canonical source: %v", err)
	}
	if n := countRows(t, d, "tool_calls"); n != 1 {
		t.Errorf("tool_calls = %d, want 1 (exact retries converge)", n)
	}
}

// codexPayload builds a Codex PostToolUse JSON payload string from a
// tool_use_id, tool_name, and the tool_response text (carried as
// aggregated_output). When toolUseID is empty, the field is omitted so
// the hook generates an id.
func codexPayload(t *testing.T, toolUseID, toolName, output string) string {
	return codexPayloadFor(t, "codex-test-session", toolUseID, toolName, map[string]any{"command": "echo"}, map[string]any{"aggregated_output": output})
}

func codexPayloadFor(t *testing.T, sessionID, toolUseID, toolName string, input, response any) string {
	t.Helper()
	m := map[string]any{
		"hook_event_name": "PostToolUse",
		"cwd":             "/tmp/project",
		"model":           "gpt-5",
		"permission_mode": "default",
		"session_id":      sessionID,
		"tool_name":       toolName,
		"tool_input":      input,
		"tool_response":   response,
		"transcript_path": nil,
		"turn_id":         "turn-" + toolUseID,
	}
	if toolUseID != "" {
		m["tool_use_id"] = toolUseID
	}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal codex payload: %v", err)
	}
	return string(b)
}

func mustCodexID(t *testing.T, sessionID, toolUseID string) string {
	t.Helper()
	id, err := identity.Derive("codex", sessionID, toolUseID)
	if err != nil {
		t.Fatalf("derive Codex id: %v", err)
	}
	return id
}

func TestHook_Codex_CanonicalIdentityIsStable(t *testing.T) {
	d := hookTestDB(t)
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	payload := codexPayload(t, "exec-runtime-id", "Bash", "hello")

	for i := 0; i < 2; i++ {
		var stdout, stderr bytes.Buffer
		if _, err := hookLogic(strings.NewReader(payload), d, &stdout, &stderr); err != nil {
			t.Fatalf("delivery %d: %v (stderr=%q)", i, err, stderr.String())
		}
	}

	sourceID := mustCodexID(t, "codex-test-session", "exec-runtime-id")
	if !idPattern.MatchString(sourceID) {
		t.Fatalf("source id = %q, want canonical id", sourceID)
	}
	if _, err := d.GetToolCall(sourceID); err != nil {
		t.Fatalf("canonical source: %v", err)
	}
	if _, err := d.GetToolCall("exec-runtime-id"); !errors.Is(err, dbpkg.ErrNotFound) {
		t.Fatalf("external runtime id lookup = %v, want not found", err)
	}
	var count int
	if err := d.DB().QueryRow(`SELECT count(*) FROM tool_calls`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Errorf("tool_calls = %d, want 1", count)
	}
}

func TestHook_Codex_ConcurrentExactRetriesDoNotDoubleCount(t *testing.T) {
	d := hookTestDB(t)
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	hookWriteUserConfig(t, `[pipeline.default]
stages = ["head:3"]
`)
	original := strings.Repeat("one two three four five six seven eight nine ten\n", 100)
	payload := codexPayload(t, "concurrent-retry", "Bash", original)

	var initialOut, initialErr bytes.Buffer
	if _, err := hookLogic(strings.NewReader(payload), d, &initialOut, &initialErr); err != nil {
		t.Fatalf("initial delivery: %v (stderr=%q)", err, initialErr.String())
	}

	const retries = 12
	start := make(chan struct{})
	errs := make(chan error, retries)
	var wg sync.WaitGroup
	for i := 0; i < retries; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			var stdout, stderr bytes.Buffer
			_, err := hookLogic(strings.NewReader(payload), d, &stdout, &stderr)
			if err != nil {
				err = fmt.Errorf("%w (stderr=%q)", err, stderr.String())
			}
			errs <- err
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Errorf("retry: %v", err)
		}
	}

	sourceID := mustCodexID(t, "codex-test-session", "concurrent-retry")
	var sourceCount, compressedCount int
	if err := d.DB().QueryRow(`SELECT count(*) FROM tool_calls WHERE id = ?`, sourceID).Scan(&sourceCount); err != nil {
		t.Fatal(err)
	}
	if err := d.DB().QueryRow(`SELECT count(*) FROM compressed WHERE source_id = ?`, sourceID).Scan(&compressedCount); err != nil {
		t.Fatal(err)
	}
	if sourceCount != 1 || compressedCount != 1 {
		t.Errorf("rows = source:%d compressed:%d, want 1 and 1", sourceCount, compressedCount)
	}
	source, err := d.GetToolCall(sourceID)
	if err != nil {
		t.Fatal(err)
	}
	session, err := d.GetSession(source.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if session.ToolCallCount != 1 {
		t.Errorf("tool_call_count = %d, want 1", session.ToolCallCount)
	}
}

func TestHook_Codex_ChangedRetryConflictsAndPreservesFirstEvidence(t *testing.T) {
	d := hookTestDB(t)
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	first := codexPayloadFor(t, "same-runtime-session", "same-runtime-id", "Bash", map[string]any{"command": "first"}, "first output")
	changed := codexPayloadFor(t, "same-runtime-session", "same-runtime-id", "Bash", map[string]any{"command": "changed"}, "changed output")

	var stdout, stderr bytes.Buffer
	if _, err := hookLogic(strings.NewReader(first), d, &stdout, &stderr); err != nil {
		t.Fatalf("first delivery: %v", err)
	}
	stdout.Reset()
	stderr.Reset()
	_, err := hookLogic(strings.NewReader(changed), d, &stdout, &stderr)
	var cliErr *Error
	if !errors.As(err, &cliErr) || cliErr.Code != CodeConflict {
		t.Fatalf("changed retry error = %v, want conflict", err)
	}

	sourceID := mustCodexID(t, "same-runtime-session", "same-runtime-id")
	persisted, err := d.GetToolCall(sourceID)
	if err != nil {
		t.Fatal(err)
	}
	if persisted.Input != `{"command":"first"}` || persisted.Output != "first output" {
		t.Errorf("persisted evidence = (%q, %q), want first delivery", persisted.Input, persisted.Output)
	}
}

func TestHook_Codex_ExactRetryIgnoresChangedNestedResponseMetadata(t *testing.T) {
	d := hookTestDB(t)
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	first := codexPayloadFor(t, "retry-session", "retry-metadata", "Bash", map[string]any{"command": "echo"}, map[string]any{
		"aggregated_output": "same output",
	})
	retry := codexPayloadFor(t, "retry-session", "retry-metadata", "Bash", map[string]any{"command": "echo"}, map[string]any{
		"aggregated_output": "same output",
		"exit_code":         17,
		"is_error":          true,
		"status":            "failed",
		"success":           false,
	})
	for i, payload := range []string{first, retry} {
		var stdout, stderr bytes.Buffer
		if _, err := hookLogic(strings.NewReader(payload), d, &stdout, &stderr); err != nil {
			t.Fatalf("delivery %d: %v (stderr=%q)", i, err, stderr.String())
		}
	}

	sourceID := mustCodexID(t, "retry-session", "retry-metadata")
	persisted, err := d.GetToolCall(sourceID)
	if err != nil {
		t.Fatal(err)
	}
	if persisted.IsError == nil || *persisted.IsError {
		t.Errorf("persisted is_error = %v, want first event-level success", persisted.IsError)
	}
	if persisted.ExitCode != nil {
		t.Errorf("persisted exit_code = %v, want no enrichment from nested retry metadata", persisted.ExitCode)
	}
	if n := countRows(t, d, "tool_calls"); n != 1 {
		t.Errorf("tool_calls = %d, want 1 exact-retry source", n)
	}
}

func TestHook_Codex_RuntimeLabelDoesNotTrustFlatPayload(t *testing.T) {
	d := hookTestDB(t)
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	payload := `{"id":"flatcodexabxxxxx","runtime":"codex","tool":"Bash","input":"echo","output":"ok","tool_response":{"success":true}}`
	var stdout, stderr bytes.Buffer
	if _, err := hookLogic(strings.NewReader(payload), d, &stdout, &stderr); err != nil {
		t.Fatalf("hookLogic: %v (stderr=%q)", err, stderr.String())
	}
	persisted, err := d.GetToolCall("flatcodexabxxxxx")
	if err != nil {
		t.Fatal(err)
	}
	if persisted.IsError != nil || persisted.ExitCode != nil {
		t.Errorf("flat runtime label inferred outcome: is_error=%v exit_code=%v", persisted.IsError, persisted.ExitCode)
	}
}

func TestHook_CodexOutput_Transforms(t *testing.T) {
	d := hookTestDB(t)
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	hookWriteUserConfig(t, `[pipeline.default]
stages = ["head:3"]
`)

	var sb strings.Builder
	for i := 0; i < 100; i++ {
		fmt.Fprintf(&sb, "line %d content here for padding\n", i)
	}
	original := sb.String()
	payload := codexPayload(t, "codxform01", "Bash", original)

	var stdout, stderr bytes.Buffer
	if _, err := hookLogic(strings.NewReader(payload), d, &stdout, &stderr); err != nil {
		t.Fatalf("hookLogic: %v (stderr=%q)", err, stderr.String())
	}

	var out codexHookOutput
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		t.Fatalf("parse codex output: %v\nstdout=%s", err, stdout.String())
	}
	if out.Decision != "block" {
		t.Errorf("decision = %q, want block", out.Decision)
	}
	if !strings.HasPrefix(out.Reason, "line 0") {
		t.Errorf("reason = %q, want compressed content starting with line 0", out.Reason)
	}
	if strings.Contains(out.Reason, "line 50") {
		t.Errorf("reason should be truncated (head:3); still contains line 50: %q", out.Reason)
	}
	if strings.Contains(out.Reason, "[ktx]") {
		t.Errorf("reason should NOT contain footer (footer off by default): %q", out.Reason)
	}
	if out.Reason == original {
		t.Error("reason equals original; want compressed (transformed)")
	}

	sourceID := mustCodexID(t, "codex-test-session", "codxform01")
	persisted, err := d.GetToolCall(sourceID)
	if err != nil {
		t.Fatalf("GetToolCall: %v", err)
	}
	if persisted.Output != original {
		t.Errorf("persisted original does not match input (reversibility)")
	}

	var comp string
	if err := d.DB().QueryRow("SELECT output FROM compressed WHERE source_id = ?", sourceID).Scan(&comp); err != nil {
		t.Fatalf("query compressed row: %v", err)
	}
	if out.Reason != comp {
		t.Errorf("reason should equal the stored compressed row content (footer off): %q vs %q", out.Reason, comp)
	}
}

func TestHook_Codex_PipelineChangeRetryReturnsFirstArtifact(t *testing.T) {
	d := hookTestDB(t)
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	hookWriteUserConfig(t, `[pipeline.default]
stages = ["head:3"]
`)

	var sb strings.Builder
	for i := 0; i < 100; i++ {
		fmt.Fprintf(&sb, "line %d content here for padding\n", i)
	}
	original := sb.String()
	payload := codexPayload(t, "pc-retry-01", "Bash", original)

	// First delivery: pipeline transforms → stored artifact + block response.
	var stdout1, stderr1 bytes.Buffer
	if _, err := hookLogic(strings.NewReader(payload), d, &stdout1, &stderr1); err != nil {
		t.Fatalf("first delivery: %v (stderr=%q)", err, stderr1.String())
	}
	var out1 codexHookOutput
	if err := json.Unmarshal(stdout1.Bytes(), &out1); err != nil {
		t.Fatalf("parse first output: %v\nstdout=%s", err, stdout1.String())
	}
	if out1.Decision != "block" {
		t.Fatalf("first decision = %q, want block", out1.Decision)
	}
	if strings.Contains(out1.Reason, "line 50") {
		t.Fatalf("first reason should be truncated (head:3); got %q", out1.Reason)
	}

	// Change config: remove the pipeline (passthrough now).
	hookWriteUserConfig(t, "")

	// Second delivery (exact retry): pipeline would not transform, but the
	// first persisted artifact must be returned, not the original output.
	var stdout2, stderr2 bytes.Buffer
	if _, err := hookLogic(strings.NewReader(payload), d, &stdout2, &stderr2); err != nil {
		t.Fatalf("second delivery: %v (stderr=%q)", err, stderr2.String())
	}
	var out2 codexHookOutput
	if err := json.Unmarshal(stdout2.Bytes(), &out2); err != nil {
		t.Fatalf("parse second output: %v\nstdout=%s", err, stdout2.String())
	}
	if out2.Decision != "block" {
		t.Fatalf("second decision = %q, want block (first artifact is authoritative)", out2.Decision)
	}
	if out2.Reason != out1.Reason {
		t.Errorf("second reason != first reason: %q vs %q (must return first artifact)", out2.Reason, out1.Reason)
	}
	if out2.Reason == original {
		t.Error("second reason equals original; want first compressed artifact (authority)")
	}

	// A malformed current config cannot invalidate the first artifact either.
	sourceID := mustCodexID(t, "codex-test-session", "pc-retry-01")
	if _, err := d.DB().Exec(`DELETE FROM compression_dispositions WHERE source_id = ?`, sourceID); err != nil {
		t.Fatal(err)
	}
	hookWriteUserConfig(t, "[pipeline.default\n")
	var stdout3, stderr3 bytes.Buffer
	if _, err := hookLogic(strings.NewReader(payload), d, &stdout3, &stderr3); err != nil {
		t.Fatalf("third delivery with malformed config: %v (stderr=%q)", err, stderr3.String())
	}
	var out3 codexHookOutput
	if err := json.Unmarshal(stdout3.Bytes(), &out3); err != nil {
		t.Fatalf("parse third output: %v\nstdout=%s", err, stdout3.String())
	}
	if out3.Decision != "block" || out3.Reason != out1.Reason {
		t.Errorf("third output = %+v, want first authoritative artifact", out3)
	}
	disposition, err := d.GetCompressionDisposition(sourceID)
	if err != nil {
		t.Fatal(err)
	}
	if disposition.Disposition != dbpkg.CompressionDispositionArtifactPersisted || disposition.ArtifactID == "" || disposition.Profile != "default" || disposition.Route != "default_fallback" {
		t.Errorf("malformed-config retry disposition = %+v", disposition)
	}

	var compCount int
	if err := d.DB().QueryRow(`SELECT count(*) FROM compressed WHERE source_id = ?`, sourceID).Scan(&compCount); err != nil {
		t.Fatal(err)
	}
	if compCount != 1 {
		t.Errorf("compressed rows = %d, want 1", compCount)
	}
}

func TestHook_Codex_RetryPromotesDispositionToFirstArtifact(t *testing.T) {
	d := hookTestDB(t)
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	original := strings.Repeat("line with enough content to compress\n", 20)
	payload := codexPayload(t, "disposition-retry", "Bash", original)
	sourceID := mustCodexID(t, "codex-test-session", "disposition-retry")

	var firstOut, firstErr bytes.Buffer
	if _, err := hookLogic(strings.NewReader(payload), d, &firstOut, &firstErr); err != nil {
		t.Fatalf("passthrough delivery: %v (stderr=%q)", err, firstErr.String())
	}
	first, err := d.GetCompressionDisposition(sourceID)
	if err != nil {
		t.Fatal(err)
	}
	if first.Disposition != dbpkg.CompressionDispositionIntentionalPassthrough || first.Profile != "default" || first.Route != "default_fallback" || first.ArtifactID != "" {
		t.Fatalf("first disposition = %+v", first)
	}

	hookWriteUserConfig(t, `[pipeline.short]
stages = ["head:1"]

[[route]]
tool = "Bash"
profile = "short"
`)
	var secondOut, secondErr bytes.Buffer
	if _, err := hookLogic(strings.NewReader(payload), d, &secondOut, &secondErr); err != nil {
		t.Fatalf("artifact delivery: %v (stderr=%q)", err, secondErr.String())
	}
	second, err := d.GetCompressionDisposition(sourceID)
	if err != nil {
		t.Fatal(err)
	}
	if second.Disposition != dbpkg.CompressionDispositionArtifactPersisted || second.ArtifactID == "" || second.Profile != "short" || second.Route != "matched" {
		t.Fatalf("promoted disposition = %+v", second)
	}

	hookWriteUserConfig(t, "")
	var thirdOut, thirdErr bytes.Buffer
	if _, err := hookLogic(strings.NewReader(payload), d, &thirdOut, &thirdErr); err != nil {
		t.Fatalf("authoritative retry: %v (stderr=%q)", err, thirdErr.String())
	}
	third, err := d.GetCompressionDisposition(sourceID)
	if err != nil {
		t.Fatal(err)
	}
	if third != second {
		t.Fatalf("artifact disposition changed on retry:\n second=%+v\n third=%+v", second, third)
	}
}

func TestHook_Codex_UnknownConfigKeysPreventTransform(t *testing.T) {
	for _, setting := range []string{"exit_staus = \"success\"", "command_prefx = \"git\"", "[pipeline.trim]\nstages = [\"head:1\"]\nrecover_foooter = true"} {
		t.Run(setting, func(t *testing.T) {
			d := hookTestDB(t)
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			hookWriteUserConfig(t, "[pipeline.default]\nstages = [\"head:1\"]\n[[route]]\nprofile = \"default\"\n"+setting+"\n")
			payload := codexPayload(t, "unknown-config-key", "Bash", strings.Repeat("important output\n", 100))
			var stdout, stderr bytes.Buffer
			if _, err := hookLogic(strings.NewReader(payload), d, &stdout, &stderr); err == nil || !strings.Contains(err.Error(), "unknown setting") {
				t.Fatalf("err=%v, want unknown setting error", err)
			}
			if stdout.Len() != 0 {
				t.Fatalf("invalid config emitted replacement output: %q", stdout.String())
			}
			disposition, err := d.GetCompressionDisposition(mustCodexID(t, "codex-test-session", "unknown-config-key"))
			if err != nil {
				t.Fatal(err)
			}
			if disposition.Disposition != dbpkg.CompressionDispositionIntentionalPassthrough || disposition.Profile != "" || disposition.Route != "" || disposition.ArtifactID != "" {
				t.Fatalf("invalid config selected a transform: %+v", disposition)
			}
		})
	}
}

func TestHook_Codex_MalformedConfigRecordsConservativePassthrough(t *testing.T) {
	d := hookTestDB(t)
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	hookWriteUserConfig(t, "[pipeline.default\n")
	payload := codexPayload(t, "malformed-config", "Bash", "raw output")

	var stdout, stderr bytes.Buffer
	if _, err := hookLogic(strings.NewReader(payload), d, &stdout, &stderr); err == nil {
		t.Fatal("malformed config unexpectedly succeeded")
	}
	disposition, err := d.GetCompressionDisposition(mustCodexID(t, "codex-test-session", "malformed-config"))
	if err != nil {
		t.Fatal(err)
	}
	if disposition.Disposition != dbpkg.CompressionDispositionIntentionalPassthrough || disposition.Profile != "" || disposition.Route != "" || disposition.ArtifactID != "" {
		t.Fatalf("malformed-config disposition = %+v", disposition)
	}
}

func TestHook_Codex_CanonicalEquivalentInputConverges(t *testing.T) {
	d := hookTestDB(t)
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	outputJSON, err := json.Marshal("some output text")
	if err != nil {
		t.Fatal(err)
	}

	// First delivery: tool_input with keys in one order.
	first := fmt.Sprintf(`{"cwd":"/tmp/project","hook_event_name":"PostToolUse","model":"gpt-5","permission_mode":"default","session_id":"codex-test-session","tool_input":{"command":"echo","cwd":"/tmp"},"tool_name":"Bash","tool_response":{"aggregated_output":%s},"tool_use_id":"canon-equiv-01","transcript_path":null,"turn_id":"turn-canon-equiv-01"}`, outputJSON)

	var stdout1, stderr1 bytes.Buffer
	if _, err := hookLogic(strings.NewReader(first), d, &stdout1, &stderr1); err != nil {
		t.Fatalf("first: %v (stderr=%q)", err, stderr1.String())
	}

	// Second delivery: same input, different key order + whitespace.
	second := fmt.Sprintf(`{"cwd":"/tmp/project","hook_event_name":"PostToolUse","model":"gpt-5","permission_mode":"default","session_id":"codex-test-session","tool_input":{ "cwd" : "/tmp" , "command" : "echo" },"tool_name":"Bash","tool_response":{"aggregated_output":%s},"tool_use_id":"canon-equiv-01","transcript_path":null,"turn_id":"turn-canon-equiv-01"}`, outputJSON)

	var stdout2, stderr2 bytes.Buffer
	if _, err := hookLogic(strings.NewReader(second), d, &stdout2, &stderr2); err != nil {
		t.Fatalf("second (canonical-equivalent): %v (stderr=%q)", err, stderr2.String())
	}

	// No conflict: one source row, first input preserved.
	sourceID := mustCodexID(t, "codex-test-session", "canon-equiv-01")
	var sourceCount int
	if err := d.DB().QueryRow(`SELECT count(*) FROM tool_calls WHERE id = ?`, sourceID).Scan(&sourceCount); err != nil {
		t.Fatal(err)
	}
	if sourceCount != 1 {
		t.Errorf("source rows = %d, want 1", sourceCount)
	}
	persisted, err := d.GetToolCall(sourceID)
	if err != nil {
		t.Fatal(err)
	}
	if persisted.Input != `{"command":"echo","cwd":"/tmp"}` {
		t.Errorf("persisted input = %q, want first delivery's input", persisted.Input)
	}
}

func TestHook_CodexOutput_Passthrough_Empty(t *testing.T) {
	d := hookTestDB(t)
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	payload := codexPayload(t, "codxpass01", "Bash", "some tool result text\n")

	var stdout, stderr bytes.Buffer
	if _, err := hookLogic(strings.NewReader(payload), d, &stdout, &stderr); err != nil {
		t.Fatalf("hookLogic: %v (stderr=%q)", err, stderr.String())
	}

	if got := strings.TrimSpace(stdout.String()); got != "{}" {
		t.Errorf("stdout = %q, want {} (passthrough, no pipeline)", got)
	}

	var out codexHookOutput
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		t.Fatalf("parse codex output: %v\nstdout=%s", err, stdout.String())
	}
	if out.Decision != "" || out.Reason != "" {
		t.Errorf("codex output = {decision:%q reason:%q}, want both empty", out.Decision, out.Reason)
	}

	persisted, err := d.GetToolCall(mustCodexID(t, "codex-test-session", "codxpass01"))
	if err != nil {
		t.Fatalf("GetToolCall: %v", err)
	}
	if persisted.Output != "some tool result text\n" {
		t.Errorf("persisted original = %q, want the tool result unchanged", persisted.Output)
	}
}

func TestHook_CodexOutput_AntiWorsening_Suppressed(t *testing.T) {
	d := hookTestDB(t)
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	hookWriteUserConfig(t, `[pipeline.default]
stages = ["strip-ansi"]
recover_footer = true
`)

	original := "\x1b[31mError\x1b[0m: build started\nsee log for details\ncheck config\nrun tests\n"
	payload := codexPayload(t, "codxsup01", "Bash", original)

	var stdout, stderr bytes.Buffer
	if _, err := hookLogic(strings.NewReader(payload), d, &stdout, &stderr); err != nil {
		t.Fatalf("hookLogic: %v (stderr=%q)", err, stderr.String())
	}

	if got := strings.TrimSpace(stdout.String()); got != "{}" {
		var out codexHookOutput
		_ = json.Unmarshal(stdout.Bytes(), &out)
		t.Errorf("stdout = %q (decision=%q reason present=%v), want {} (anti-worsening gate suppressed)", got, out.Decision, out.Reason != "")
	}

	persisted, err := d.GetToolCall(mustCodexID(t, "codex-test-session", "codxsup01"))
	if err != nil {
		t.Fatalf("GetToolCall: %v", err)
	}
	if persisted.Output != original {
		t.Errorf("persisted original = %q, want unchanged (suppressed transform)", persisted.Output)
	}
	disposition, err := d.GetCompressionDisposition(mustCodexID(t, "codex-test-session", "codxsup01"))
	if err != nil {
		t.Fatalf("GetCompressionDisposition: %v", err)
	}
	if disposition.Disposition != dbpkg.CompressionDispositionAntiWorseningRejected || disposition.ArtifactID != "" {
		t.Errorf("disposition = %+v, want anti-worsening rejection", disposition)
	}
}

func TestHook_CodexOutput_OpenCode_KeepsEnvelope(t *testing.T) {
	d := hookTestDB(t)
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	payload := `{"runtime":"opencode","id":"ocenv01","timestamp":"2026-07-11T12:00:00Z","input":{"tool":"bash","args":{"command":"echo hi"}},"output":{"output":"open code result"}}`

	var stdout, stderr bytes.Buffer
	if _, err := hookLogic(strings.NewReader(payload), d, &stdout, &stderr); err != nil {
		t.Fatalf("hookLogic: %v (stderr=%q)", err, stderr.String())
	}

	var env hookEnvelope
	if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
		t.Fatalf("parse envelope: %v\nstdout=%s", err, stdout.String())
	}
	if env.Output != "open code result" {
		t.Errorf("envelope output = %q, want open code result (passthrough)", env.Output)
	}
	if env.CompressedID != nil {
		t.Errorf("compressed_id = %v, want null (no pipeline)", env.CompressedID)
	}
	// The payload lacks native sessionID/callID, so the hook assigns
	// a fresh NanoID rather than preserving the caller-supplied id.
	if env.SourceID == "ocenv01" {
		t.Errorf("source_id = caller-supplied %q, want fresh NanoID (no native schema)", env.SourceID)
	}
	if !idPattern.MatchString(env.SourceID) {
		t.Errorf("source_id = %q, want 16-char lowercase id", env.SourceID)
	}

	var spoof codexHookOutput
	_ = json.Unmarshal(stdout.Bytes(), &spoof)
	if spoof.Decision != "" || spoof.Reason != "" {
		t.Errorf("OpenCode payload must NOT emit codex decision/reason; got decision=%q reason=%q", spoof.Decision, spoof.Reason)
	}
}

func TestHook_CodexOutput_Footer_Transforms(t *testing.T) {
	d := hookTestDB(t)
	hookChdirTemp(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	hookWriteUserConfig(t, `[pipeline.default]
stages = ["head:3"]
recover_footer = true
`)

	var sb strings.Builder
	for i := 0; i < 100; i++ {
		fmt.Fprintf(&sb, "line %d content here for padding\n", i)
	}
	payload := codexPayload(t, "codxfoot01", "Bash", sb.String())

	var stdout, stderr bytes.Buffer
	if _, err := hookLogic(strings.NewReader(payload), d, &stdout, &stderr); err != nil {
		t.Fatalf("hookLogic: %v (stderr=%q)", err, stderr.String())
	}

	var out codexHookOutput
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		t.Fatalf("parse codex output: %v\nstdout=%s", err, stdout.String())
	}
	if out.Decision != "block" {
		t.Errorf("decision = %q, want block", out.Decision)
	}
	if !strings.HasPrefix(out.Reason, "line 0") {
		t.Errorf("reason = %q, want compressed content starting with line 0", out.Reason)
	}
	footerMarker := "\n[ktx]"
	if !strings.Contains(out.Reason, footerMarker) {
		t.Errorf("reason should contain the recovery footer marker %q: %q", footerMarker, out.Reason)
	}
	if idx := strings.Index(out.Reason, footerMarker); idx <= 0 || !strings.HasPrefix(out.Reason, "line 0") {
		t.Errorf("footer must follow the compressed content, not precede it: %q", out.Reason)
	}
}

func TestExtractCodexFields_Direct(t *testing.T) {
	// The extraction logic lives in the hook layer
	// (internal/cli), not in the stream parser. Calling the function
	// directly from a test in package cli confirms the placement.
	t.Run("tool_name and tool_input, aggregated_output response", func(t *testing.T) {
		toolInputRaw := json.RawMessage(`{"command":"echo hi"}`)
		toolResponseRaw := json.RawMessage(`{"aggregated_output":"result"}`)
		tool, input, output := extractCodexFields("Bash", toolInputRaw, toolResponseRaw)
		if tool != "Bash" {
			t.Errorf("tool = %q, want Bash", tool)
		}
		if !strings.Contains(input, "echo hi") {
			t.Errorf("input = %q, want stringified tool_input containing echo hi", input)
		}
		if output != "result" {
			t.Errorf("output = %q, want result", output)
		}
	})

	t.Run("bare string response", func(t *testing.T) {
		toolResponseRaw := json.RawMessage(`"bare"`)
		_, _, output := extractCodexFields("Bash", nil, toolResponseRaw)
		if output != "bare" {
			t.Errorf("output = %q, want bare", output)
		}
	})

	t.Run("object response with output field", func(t *testing.T) {
		toolResponseRaw := json.RawMessage(`{"output":"result"}`)
		_, _, output := extractCodexFields("Bash", nil, toolResponseRaw)
		if output != "result" {
			t.Errorf("output = %q, want result", output)
		}
	})

	t.Run("object response with text field", func(t *testing.T) {
		toolResponseRaw := json.RawMessage(`{"text":"result"}`)
		_, _, output := extractCodexFields("Bash", nil, toolResponseRaw)
		if output != "result" {
			t.Errorf("output = %q, want result", output)
		}
	})

	t.Run("object response without recognised field", func(t *testing.T) {
		toolResponseRaw := json.RawMessage(`{"foo":"bar"}`)
		_, _, output := extractCodexFields("Bash", nil, toolResponseRaw)
		if !strings.Contains(output, "foo") {
			t.Errorf("output = %q, want stringified object (fallback)", output)
		}
	})

	t.Run("empty tool name falls back to unknown", func(t *testing.T) {
		tool, _, _ := extractCodexFields("", nil, nil)
		if tool != "unknown" {
			t.Errorf("tool = %q, want unknown (fallback)", tool)
		}
	})
}

func TestExtractOpenCodeFields_Direct(t *testing.T) {
	// The extraction logic lives in the hook layer (internal/cli),
	// not in the stream parser (internal/parser). Calling the function
	// directly from a test in package cli confirms the placement.
	t.Run("input with tool and args, output object", func(t *testing.T) {
		inputRaw := json.RawMessage(`{"tool":"bash","args":{"command":"echo hi"}}`)
		outputRaw := json.RawMessage(`{"output":"result"}`)
		tool, input, output, _, _ := extractOpenCodeFields(inputRaw, outputRaw)
		if tool != "bash" {
			t.Errorf("tool = %q, want bash", tool)
		}
		if !strings.Contains(input, "echo hi") {
			t.Errorf("input = %q, want stringified args containing echo hi", input)
		}
		if output != "result" {
			t.Errorf("output = %q, want result", output)
		}
	})

	t.Run("bare string output", func(t *testing.T) {
		outputRaw := json.RawMessage(`"bare"`)
		_, _, output, _, _ := extractOpenCodeFields(nil, outputRaw)
		if output != "bare" {
			t.Errorf("output = %q, want bare", output)
		}
	})

	t.Run("object output without output field", func(t *testing.T) {
		outputRaw := json.RawMessage(`{"foo":"bar"}`)
		_, _, output, _, _ := extractOpenCodeFields(nil, outputRaw)
		if !strings.Contains(output, "foo") {
			t.Errorf("output = %q, want stringified object (fallback)", output)
		}
	})

	t.Run("input without tool name", func(t *testing.T) {
		inputRaw := json.RawMessage(`{"args":{"command":"echo"}}`)
		tool, _, _, _, _ := extractOpenCodeFields(inputRaw, nil)
		if tool != "unknown" {
			t.Errorf("tool = %q, want unknown (fallback)", tool)
		}
	})

	t.Run("native sessionID and callID extracted", func(t *testing.T) {
		inputRaw := json.RawMessage(`{"tool":"bash","sessionID":"ses-123","callID":"call-456","args":{}}`)
		_, _, _, sessionID, callID := extractOpenCodeFields(inputRaw, nil)
		if sessionID != "ses-123" {
			t.Errorf("sessionID = %q, want ses-123", sessionID)
		}
		if callID != "call-456" {
			t.Errorf("callID = %q, want call-456", callID)
		}
	})

	t.Run("native fields empty when absent", func(t *testing.T) {
		inputRaw := json.RawMessage(`{"tool":"bash","args":{}}`)
		_, _, _, sessionID, callID := extractOpenCodeFields(inputRaw, nil)
		if sessionID != "" || callID != "" {
			t.Errorf("sessionID=%q callID=%q, want empty (no native schema)", sessionID, callID)
		}
	})
}

func TestHook_DefaultTimeoutWhenOmitted(t *testing.T) {
	t.Run("ktx.toml without timeout → 2s default", func(t *testing.T) {
		hookChdirTemp(t)
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
		hookWriteUserConfig(t, `[pipeline.default]
stages = ["head:3"]
`)

		cfg, err := config.Load()
		if err != nil {
			t.Fatalf("config.Load: %v", err)
		}
		if config.ResolveTimeout(cfg, "default") != config.DefaultPipelineTimeout {
			t.Errorf("PipelineTimeout = %v, want %v (default 2s when omitted)", config.ResolveTimeout(cfg, "default"), config.DefaultPipelineTimeout)
		}
		if config.DefaultPipelineTimeout != 2*time.Second {
			t.Errorf("DefaultPipelineTimeout = %v, want 2s", config.DefaultPipelineTimeout)
		}
	})

	t.Run("no ktx.toml → 2s default (passthrough path)", func(t *testing.T) {
		hookChdirTemp(t)
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())

		cfg, err := config.Load()
		if err != nil {
			t.Fatalf("config.Load: %v", err)
		}
		if config.ResolveTimeout(cfg, "default") != config.DefaultPipelineTimeout {
			t.Errorf("PipelineTimeout = %v, want %v (default 2s on passthrough path)", config.ResolveTimeout(cfg, "default"), config.DefaultPipelineTimeout)
		}
	})
}

func TestHook_SessionIDGuard(t *testing.T) {
	t.Run("KTX_SESSION_ID set → noop (nil, nil), no stdin read, no stdout, no db write", func(t *testing.T) {
		t.Setenv("KTX_SESSION_ID", "test-session-id")

		d := hookTestDB(t)
		hookChdirTemp(t)
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())

		stdin := &trackingReader{r: strings.NewReader(`{"id":"sess-01","tool":"bash","output":"data"}`)}
		var stdout, stderr bytes.Buffer

		result, err := hookLogic(stdin, d, &stdout, &stderr)
		if err != nil {
			t.Fatalf("hookLogic err = %v, want nil", err)
		}
		if result != nil {
			t.Errorf("result = %v, want nil (no stdout payload)", result)
		}
		if stdout.Len() != 0 {
			t.Errorf("stdout = %q, want empty", stdout.String())
		}
		if stderr.Len() != 0 {
			t.Errorf("stderr = %q, want empty", stderr.String())
		}
		if got := stdin.bytes(); got != 0 {
			t.Errorf("stdin read %d bytes, want 0 (must not read stdin)", got)
		}
		if _, err := d.GetToolCall("sess-01"); !errors.Is(err, dbpkg.ErrNotFound) {
			t.Errorf("GetToolCall(sess-01) err = %v, want %v (no row should be persisted)", err, dbpkg.ErrNotFound)
		}
	})

	t.Run("KTX_SESSION_ID unset → normal processing writes envelope to stdout", func(t *testing.T) {
		d := hookTestDB(t)
		hookChdirTemp(t)
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())

		payload := `{"id":"sessacxxxxxxxxxx","tool":"bash","input":"echo hi","output":"hi\n","content_hash":"","timestamp":"2026-07-01T12:00:00Z"}`
		var stdout, stderr bytes.Buffer

		_, err := hookLogic(strings.NewReader(payload), d, &stdout, &stderr)
		if err != nil {
			t.Fatalf("hookLogic err = %v, want nil", err)
		}
		if stdout.Len() == 0 {
			t.Fatal("stdout empty, want envelope written (normal processing)")
		}
		var env hookEnvelope
		if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
			t.Fatalf("parse envelope: %v\nstdout=%s", err, stdout.String())
		}
		if env.Output != "hi\n" {
			t.Errorf("output = %q, want %q (passthrough)", env.Output, "hi\n")
		}
		if env.SourceID != "sessacxxxxxxxxxx" {
			t.Errorf("source_id = %q, want sess-02", env.SourceID)
		}
		if env.CompressedID != nil {
			t.Errorf("compressed_id = %v, want null (no pipeline)", env.CompressedID)
		}
	})
}

type trackingReader struct {
	r *strings.Reader
	n int64
}

func (tr *trackingReader) Read(p []byte) (int, error) {
	n, err := tr.r.Read(p)
	tr.n += int64(n)
	return n, err
}

func (tr *trackingReader) bytes() int64 {
	return tr.n
}
