package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jgabor/ktx/internal/benchcontract"
	dbpkg "github.com/jgabor/ktx/internal/db"
)

func TestNormalizeRuntimeEventKinds(t *testing.T) {
	tests := []struct {
		raw, kind string
	}{
		{`{"id":"evt_1","type":"session.step.ended","data":{"sessionID":"ses","assistantMessageID":"message","finish":"stop","cost":0,"tokens":{"input":0,"output":0,"reasoning":0,"cache":{"read":0,"write":0}}}}`, "model_step"},
		{`{"id":"evt_1","type":"session.retry.scheduled","data":{"sessionID":"ses"}}`, "retry"},
		{`{"id":"evt_1","type":"session.compaction.started","data":{"sessionID":"ses"}}`, "compaction"},
		{`{"id":"evt_1","type":"session.compaction.ended","data":{"sessionID":"ses"}}`, "compaction"},
		{`{"id":"evt_1","type":"session.step.failed","data":{"sessionID":"ses","error":"secret body"}}`, "interruption"},
		{`{"id":"evt_1","type":"session.execution.interrupted","data":{"sessionID":"ses"}}`, "interruption"},
		{`{"id":"evt_1","type":"session.execution.failed","data":{"sessionID":"ses"}}`, "interruption"},
		{`{"id":"evt_1","type":"session.execution.succeeded","data":{"sessionID":"ses"}}`, "other"},
	}
	for _, test := range tests {
		input, observation, err := normalizeRuntimeEvent(json.RawMessage(test.raw))
		if err != nil || input.Kind != test.kind || input.SourceSessionID == nil || *input.SourceSessionID != "ses" {
			t.Fatalf("%s: input=%#v err=%v", test.raw, input, err)
		}
		if (test.kind == "model_step") != (observation != nil) {
			t.Fatalf("%s: observation=%#v", test.raw, observation)
		}
		if observation != nil && (observation.PartID != "prt_1" || observation.RuntimeVersion != benchcontract.RuntimeVersion) {
			t.Fatalf("observation=%#v", observation)
		}
	}
}

func TestRequiredCollectorCommandsUseExactPrecreatedOwner(t *testing.T) {
	database, err := dbpkg.Open(filepath.Join(t.TempDir(), "attempt.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	openedAt := time.Now().UTC().Format(time.RFC3339Nano)
	interval, err := database.CreateBenchmarkEventInterval("attempt", benchcontract.Runtime, benchcontract.RuntimeVersion, benchcontract.ContractVersion, openedAt)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(benchcontract.SessionEnv, interval.SessionID)
	t.Setenv(benchcontract.IntervalEnv, interval.ID)
	t.Setenv(benchcontract.ContractEnv, benchcontract.ContractVersion)
	t.Setenv(benchcontract.CollectorModeEnv, benchcontract.CollectorRequired)
	runtimeDir := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", runtimeDir)
	var stdout, stderr bytes.Buffer
	if _, err := telemetryLogic([]string{"collector-open"}, FormatJSON, strings.NewReader(`{"epoch_id":"epoch"}`), database, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	var openAck runtimeEventAck
	if err := json.Unmarshal(stdout.Bytes(), &openAck); err != nil || !openAck.OK || openAck.SessionID != interval.SessionID || openAck.Ordinal != 1 {
		t.Fatalf("ack=%#v err=%v", openAck, err)
	}
	stdout.Reset()
	payload := `{"epoch_id":"epoch","epoch_ordinal":1,"after_ordinal":1,"event":{"id":"evt_part","type":"session.step.ended","data":{"sessionID":"runtime","assistantMessageID":"message","finish":"stop","cost":0,"tokens":{"input":0,"output":0,"reasoning":0,"cache":{"read":0,"write":0}}}}}`
	if _, err := telemetryLogic([]string{"event-record"}, FormatJSON, strings.NewReader(payload), database, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	loaded, err := database.LoadRuntimeEventInterval(interval.ID)
	if err != nil || loaded.EventCount != 2 || len(loaded.Events) != 2 || loaded.Events[1].Kind != "model_step" {
		t.Fatalf("interval=%#v err=%v", loaded, err)
	}
	stdout.Reset()
	stale := `{"epoch_id":"epoch","epoch_ordinal":2,"after_ordinal":1,"event":{"id":"evt_2","type":"session.retry.scheduled","data":{}}}`
	if _, err := telemetryLogic([]string{"event-record"}, FormatJSON, strings.NewReader(stale), database, &stdout, &stderr); err == nil {
		t.Fatal("event-record accepted a stale global ordinal")
	}
	loaded, err = database.LoadRuntimeEventInterval(interval.ID)
	if err != nil || loaded.EventCount != 2 {
		t.Fatalf("stale event changed interval=%#v err=%v", loaded, err)
	}
	entries, err := filepath.Glob(filepath.Join(runtimeDir, "ktx", "sessions", "*.json"))
	if err != nil || len(entries) != 0 {
		t.Fatalf("parent session files=%v err=%v", entries, err)
	}
}

func TestRequiredCueDeliveryRejectsIntervalOwnershipMismatch(t *testing.T) {
	database, err := dbpkg.Open(filepath.Join(t.TempDir(), "attempt.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	openedAt := time.Now().UTC().Format(time.RFC3339Nano)
	interval, err := database.CreateBenchmarkEventInterval("attempt", benchcontract.Runtime, benchcontract.RuntimeVersion, benchcontract.ContractVersion, openedAt)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := database.EnsureCollectionInterval(interval.ID, []string{"run"}, openedAt); err != nil {
		t.Fatal(err)
	}
	t.Setenv(benchcontract.SessionEnv, interval.SessionID)
	t.Setenv(benchcontract.IntervalEnv, interval.ID)
	t.Setenv(benchcontract.ContractEnv, benchcontract.ContractVersion)
	t.Setenv(benchcontract.CollectorModeEnv, benchcontract.CollectorRequired)
	if _, err := telemetryLogic([]string{"collector-open"}, FormatJSON, strings.NewReader(`{"epoch_id":"epoch"}`), database, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	t.Setenv(benchcontract.SessionEnv, "wrongwrongwrongw")
	var stdout bytes.Buffer
	err = acknowledgeRecoveryCue(nil, strings.NewReader(`{}`), database, &stdout)
	if err == nil || !strings.Contains(err.Error(), "benchmark interval owner is unavailable") || stdout.Len() != 0 {
		t.Fatalf("err=%v stdout=%q", err, stdout.String())
	}
}

func TestRequiredRecoveryOwnerUsesIntervalAcrossMountedDatabasePath(t *testing.T) {
	database, err := dbpkg.Open(filepath.Join(t.TempDir(), "attempt.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	openedAt := time.Now().UTC().Format(time.RFC3339Nano)
	interval, err := database.CreateBenchmarkEventInterval("attempt", benchcontract.Runtime, benchcontract.RuntimeVersion, benchcontract.ContractVersion, openedAt)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := database.EnsureCollectionInterval(interval.ID, []string{"run"}, openedAt); err != nil {
		t.Fatal(err)
	}
	if _, err := database.DB().Exec(`UPDATE collection_intervals SET database_target='/host/owner/attempt.db' WHERE id=?`, interval.ID); err != nil {
		t.Fatal(err)
	}
	t.Setenv(benchcontract.SessionEnv, interval.SessionID)
	t.Setenv(benchcontract.IntervalEnv, interval.ID)
	t.Setenv(benchcontract.ContractEnv, benchcontract.ContractVersion)
	t.Setenv(benchcontract.CollectorModeEnv, benchcontract.CollectorRequired)
	if _, err := telemetryLogic([]string{"collector-open"}, FormatJSON, strings.NewReader(`{"epoch_id":"epoch"}`), database, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	collection, session, present, err := recoveryEvidenceOwner(database)
	if err != nil || !present || collection != interval.ID || session != interval.SessionID {
		t.Fatalf("collection=%q session=%q present=%v err=%v", collection, session, present, err)
	}
}

func TestBenchAgentRejectsPartialCollectorEnvironmentBeforeAuth(t *testing.T) {
	t.Setenv("KTX_BENCH_COLLECTOR_MODE", "required")
	t.Setenv("OPENCODE_AUTH_PATH", filepath.Join(t.TempDir(), "missing-auth"))
	var stdout, stderr bytes.Buffer
	code := runBenchAgent([]string{"-m", "openai/test", "prompt"}, Options{Format: FormatText}, &stdout, &stderr)
	if code != ExitUsage || !strings.Contains(stderr.String(), "benchmark event collection requires") || strings.Contains(stderr.String(), "auth missing") {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
}

func TestRequiredCollectorAcknowledgesExactDuplicateAndContinues(t *testing.T) {
	database, err := dbpkg.OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	interval, err := database.CreateBenchmarkEventInterval("attempt", benchcontract.Runtime, benchcontract.RuntimeVersion, benchcontract.ContractVersion, "open")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(benchcontract.SessionEnv, interval.SessionID)
	t.Setenv(benchcontract.IntervalEnv, interval.ID)
	t.Setenv(benchcontract.ContractEnv, benchcontract.ContractVersion)
	t.Setenv(benchcontract.CollectorModeEnv, benchcontract.CollectorRequired)
	var stdout, stderr bytes.Buffer
	if _, err := telemetryLogic([]string{"collector-open"}, FormatJSON, strings.NewReader(`{"epoch_id":"epoch"}`), database, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	step := func(epoch, after int, part string, input int) runtimeEventAck {
		t.Helper()
		stdout.Reset()
		payload := fmt.Sprintf(`{"epoch_id":"epoch","epoch_ordinal":%d,"after_ordinal":%d,"event":{"id":"evt_%s","type":"session.step.ended","data":{"sessionID":"runtime","assistantMessageID":"message-%s","finish":"stop","cost":0,"tokens":{"input":%d,"output":0,"reasoning":0,"cache":{"read":0,"write":0}}}}}`, epoch, after, part, part, input)
		if _, err := telemetryLogic([]string{"event-record"}, FormatJSON, strings.NewReader(payload), database, &stdout, &stderr); err != nil {
			t.Fatalf("event %d: %v", epoch, err)
		}
		var ack runtimeEventAck
		if err := json.Unmarshal(stdout.Bytes(), &ack); err != nil {
			t.Fatal(err)
		}
		return ack
	}
	for index, input := range []struct {
		part  string
		value int
		class string
	}{{"w1", 10, dbpkg.ModelStepAccepted}, {"w2", 20, dbpkg.ModelStepAccepted}, {"w2", 20, dbpkg.ModelStepExactDuplicate}, {"w3", 30, dbpkg.ModelStepAccepted}} {
		ack := step(index+1, index+1, input.part, input.value)
		if ack.Ordinal != uint64(index+2) || ack.ModelStepClassification == nil || *ack.ModelStepClassification != input.class {
			t.Fatalf("ack %d=%#v", index, ack)
		}
	}
	loaded, err := database.LoadRuntimeEventInterval(interval.ID)
	if err != nil || loaded.EventCount != 5 || loaded.ContradictionCount != 0 {
		t.Fatalf("interval=%#v err=%v", loaded, err)
	}
	observations, err := database.ListSessionTelemetry(interval.SessionID, 10)
	if err != nil || len(observations) != 3 || observations[0].PartID != "prt_w1" || observations[1].PartID != "prt_w2" || observations[2].PartID != "prt_w3" {
		t.Fatalf("accepted observations=%#v err=%v", observations, err)
	}
}

func TestRequiredCollectorConflictingDuplicateFailsAfterCommit(t *testing.T) {
	database, err := dbpkg.OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	interval, err := database.CreateBenchmarkEventInterval("attempt", benchcontract.Runtime, benchcontract.RuntimeVersion, benchcontract.ContractVersion, "open")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(benchcontract.SessionEnv, interval.SessionID)
	t.Setenv(benchcontract.IntervalEnv, interval.ID)
	t.Setenv(benchcontract.ContractEnv, benchcontract.ContractVersion)
	t.Setenv(benchcontract.CollectorModeEnv, benchcontract.CollectorRequired)
	var stdout, stderr bytes.Buffer
	if _, err := telemetryLogic([]string{"collector-open"}, FormatJSON, strings.NewReader(`{"epoch_id":"epoch"}`), database, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	record := func(epoch, after, input int) error {
		stdout.Reset()
		payload := fmt.Sprintf(`{"epoch_id":"epoch","epoch_ordinal":%d,"after_ordinal":%d,"event":{"id":"evt_part","type":"session.step.ended","data":{"sessionID":"runtime","assistantMessageID":"message","finish":"stop","cost":0,"tokens":{"input":%d,"output":0,"reasoning":0,"cache":{"read":0,"write":0}}}}}`, epoch, after, input)
		_, err := telemetryLogic([]string{"event-record"}, FormatJSON, strings.NewReader(payload), database, &stdout, &stderr)
		return err
	}
	if err := record(1, 1, 10); err != nil {
		t.Fatal(err)
	}
	if err := record(2, 2, 11); err == nil || !strings.Contains(err.Error(), "conflicting duplicate model step retained") {
		t.Fatalf("conflicting callback err=%v", err)
	}
	loaded, err := database.LoadRuntimeEventInterval(interval.ID)
	if err != nil || loaded.EventCount != 3 || loaded.ContradictionCount != 1 || loaded.Events[2].ModelStepClassification == nil || *loaded.Events[2].ModelStepClassification != dbpkg.ModelStepConflictingDuplicate {
		t.Fatalf("retained conflict=%#v err=%v", loaded, err)
	}
	observations, err := database.ListSessionTelemetry(interval.SessionID, 10)
	if err != nil || len(observations) != 1 || observations[0].UncachedInput.Value == nil || *observations[0].UncachedInput.Value != 10 {
		t.Fatalf("first telemetry=%#v err=%v", observations, err)
	}
}

// A run counts as complete only when every session that took a model step also
// recorded its successful end after the last step.
func TestCollectorIntervalRequiresTheEndOfEverySession(t *testing.T) {
	const ended, stepped = "session.execution.succeeded", "session.step.ended"
	for name, test := range map[string]struct {
		events [][2]string // session and event type
		want   string
	}{
		"no events":              {nil, "missing events"},
		"no model step":          {[][2]string{{"a", ended}}, "no model steps"},
		"ended":                  {[][2]string{{"a", stepped}, {"a", stepped}, {"a", ended}}, ""},
		"stopped after a step":   {[][2]string{{"a", stepped}}, "no successful end"},
		"failed":                 {[][2]string{{"a", stepped}, {"a", "session.execution.failed"}}, "no successful end"},
		"step after the end":     {[][2]string{{"a", stepped}, {"a", ended}, {"a", stepped}}, "no successful end"},
		"two sessions ended":     {[][2]string{{"a", stepped}, {"b", stepped}, {"b", ended}, {"a", ended}}, ""},
		"one of two never ended": {[][2]string{{"a", stepped}, {"b", stepped}, {"a", ended}}, "no successful end"},
		"ended without a step":   {[][2]string{{"a", stepped}, {"a", ended}, {"b", ended}}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			database, err := dbpkg.OpenMemory()
			if err != nil {
				t.Fatal(err)
			}
			defer database.Close()
			interval, err := database.CreateBenchmarkEventInterval("attempt", benchcontract.Runtime, benchcontract.RuntimeVersion, benchcontract.ContractVersion, "open")
			if err != nil {
				t.Fatal(err)
			}
			env := benchcontract.Environment{SessionID: interval.SessionID, IntervalID: interval.ID, Contract: benchcontract.ContractVersion, Mode: benchcontract.CollectorRequired}
			t.Setenv(benchcontract.SessionEnv, env.SessionID)
			t.Setenv(benchcontract.IntervalEnv, env.IntervalID)
			t.Setenv(benchcontract.ContractEnv, env.Contract)
			t.Setenv(benchcontract.CollectorModeEnv, env.Mode)
			record := func(command, payload string) {
				t.Helper()
				var stdout, stderr bytes.Buffer
				if _, err := telemetryLogic([]string{command}, FormatJSON, strings.NewReader(payload), database, &stdout, &stderr); err != nil {
					t.Fatal(err)
				}
			}
			if test.events != nil {
				record("collector-open", `{"epoch_id":"epoch"}`)
			}
			for index, event := range test.events {
				record("event-record", fmt.Sprintf(`{"epoch_id":"epoch","epoch_ordinal":%d,"after_ordinal":%d,"event":{"id":"evt_%d","type":%q,"data":{"sessionID":%q,"assistantMessageID":"message-%d","finish":"stop","cost":0,"tokens":{"input":1,"output":1,"reasoning":0,"cache":{"read":0,"write":0}}}}}`,
					index+1, index+1, index, event[1], event[0], index))
			}
			loaded, err := database.LoadRuntimeEventInterval(interval.ID)
			if err != nil {
				t.Fatal(err)
			}
			err = validateCompleteCollectorInterval(loaded, env)
			if test.want == "" && err != nil || test.want != "" && (err == nil || !strings.Contains(err.Error(), test.want)) {
				t.Fatalf("err=%v want %q", err, test.want)
			}
		})
	}
}
