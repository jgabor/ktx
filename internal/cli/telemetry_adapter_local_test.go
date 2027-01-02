package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jgabor/ktx/internal/benchcontract"
	dbpkg "github.com/jgabor/ktx/internal/db"
	"github.com/jgabor/ktx/internal/telemetry"
	"github.com/jgabor/ktx/internal/telemetry/opencode"
	"github.com/jgabor/ktx/internal/testjs"
)

type durableCase struct {
	Name       string                     `json:"name"`
	Required   bool                       `json:"required"`
	State      telemetry.MeasurementState `json:"state"`
	Event      json.RawMessage            `json:"event"`
	JavaScript string
}

type telemetryDiagnosticWriter func([]byte) (int, error)

func (w telemetryDiagnosticWriter) Write(p []byte) (int, error) { return w(p) }

func TestWrapperTelemetryLocalDurableRedelivery(t *testing.T) {
	root, binary, _, path := localTelemetryAdapter(t, false)
	d, err := dbpkg.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, err := d.DB().Exec(`CREATE TRIGGER fail_telemetry BEFORE INSERT ON session_telemetry BEGIN SELECT RAISE(FAIL, 'controlled persistence failure'); END`); err != nil {
		t.Fatal(err)
	}
	release := filepath.Join(root, "continue")
	runtimePath := filepath.Join(root, "opencode")
	conflict := strings.Replace(durableStep, `"cost":0.25`, `"cost":9`, 1)
	script := "#!/bin/sh\nprintf '%s\\n' '" + durableStep + "'\nwhile [ ! -e " + strconv.Quote(release) + " ]; do sleep 0.01; done\nprintf '%s\\n' '" + conflict + "' '" + durableStep + "' '" + durableStep + "'\n"
	if err := os.WriteFile(runtimePath, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.WriteFile(release, nil, 0o600) })
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "run", "--quiet", runtimePath)
	cmd.Dir = root
	cmd.Stdin = strings.NewReader("")
	var stdout, stderr bytes.Buffer
	var recoveredAt time.Time
	cmd.Stdout = &stdout
	cmd.Stderr = telemetryDiagnosticWriter(func(p []byte) (int, error) {
		_, _ = stderr.Write(p)
		if recoveredAt.IsZero() && strings.Contains(stderr.String(), "controlled persistence failure") {
			recoveredAt = time.Now().UTC()
			if _, err := d.DB().Exec(`DROP TRIGGER fail_telemetry`); err != nil {
				return 0, err
			}
			if err := os.WriteFile(release, nil, 0o600); err != nil {
				return 0, err
			}
		}
		return len(p), nil
	})
	if err := cmd.Run(); err != nil {
		t.Fatalf("local wrapper: %v stdout=%s stderr=%s", err, &stdout, &stderr)
	}
	var count int
	var cost float64
	var capturedAt string
	if err := d.DB().QueryRow(`SELECT count(*),sum(cost),min(captured_at) FROM session_telemetry`).Scan(&count, &cost, &capturedAt); err != nil {
		t.Fatal(err)
	}
	when, err := time.Parse(time.RFC3339Nano, capturedAt)
	if err != nil || count != 1 || cost != 0.25 || !when.Before(recoveredAt) {
		t.Fatalf("count=%d cost=%f captured=%s recovered=%s err=%v", count, cost, capturedAt, recoveredAt, err)
	}
	if stdout.String() != durableStep+"\n"+conflict+"\n"+durableStep+"\n"+durableStep+"\n" {
		t.Fatalf("wrapper forwarding changed: %s", &stdout)
	}
}

func durableCases(t *testing.T) []durableCase {
	t.Helper()
	data, err := os.ReadFile("../telemetry/opencode/testdata/durable_cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []durableCase
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	return append(cases, durableNumberCases(t, cases[4].Event)...)
}

// The same cases feed Go and the real generated adapter. NaN has no JSON
// number representation, so Go receives the existing malformed string form.
func durableNumberCases(t *testing.T, base json.RawMessage) []durableCase {
	t.Helper()
	data, err := os.ReadFile("../telemetry/opencode/testdata/durable_numbers.json")
	if err != nil {
		t.Fatal(err)
	}
	var numbers []struct {
		Name       string
		JSON       json.RawMessage
		JavaScript string
		State      telemetry.MeasurementState
		CostState  telemetry.MeasurementState `json:"cost_state"`
	}
	if err := json.Unmarshal(data, &numbers); err != nil {
		t.Fatal(err)
	}
	var cases []durableCase
	for _, number := range numbers {
		for _, field := range []string{"cost", "tokens", "tokens.input", "tokens.output", "tokens.reasoning", "tokens.cache", "tokens.cache.read", "tokens.cache.write"} {
			var event map[string]any
			if err := json.Unmarshal(base, &event); err != nil {
				t.Fatal(err)
			}
			target := event["data"].(map[string]any)
			path := strings.Split(field, ".")
			for _, key := range path[:len(path)-1] {
				target = target[key].(map[string]any)
			}
			target[path[len(path)-1]] = "$measurement"
			encoded, err := json.Marshal(event)
			if err != nil {
				t.Fatal(err)
			}
			raw := strings.Replace(string(encoded), `"$measurement"`, string(number.JSON), 1)
			js := number.JavaScript
			if js == "" {
				js = string(number.JSON)
			}
			js = strings.Replace(string(encoded), `"$measurement"`, js, 1)
			state := number.State
			if field == "cost" {
				state = number.CostState
			} else if (field == "tokens" || field == "tokens.cache") && state == telemetry.MeasurementMeasured {
				state = telemetry.MeasurementMalformed // Numbers are not measurement containers.
			}
			want, err := opencode.DecodeStepEnded([]byte(raw), opencode.RuntimeVersion)
			if err != nil {
				t.Fatal(err)
			}
			for key, got := range map[string]telemetry.MeasurementState{
				"cost": want.Cost.State, "tokens.input": want.Tokens.Input.State,
				"tokens.output": want.Tokens.Output.State, "tokens.reasoning": want.Tokens.Reasoning.State,
				"tokens.cache.read": want.Tokens.CacheRead.State, "tokens.cache.write": want.Tokens.CacheWrite.State,
			} {
				if (key == field || strings.HasPrefix(key, field+".")) && got != state {
					t.Fatalf("%s/%s: %s state=%s want=%s", number.Name, field, key, got, state)
				}
			}
			cases = append(cases, durableCase{
				Name:  "number/" + number.Name + "/" + field,
				Event: json.RawMessage(raw), JavaScript: js, State: want.Cost.State, Required: state == telemetry.MeasurementMeasured,
			})
		}
	}
	return cases
}

func telemetryOwner(t *testing.T, path string, required bool) (*dbpkg.DB, string) {
	t.Helper()
	d, err := dbpkg.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	t.Setenv(benchcontract.CollectorModeEnv, "")
	if !required {
		if err := d.InsertSession(&dbpkg.Session{ID: "owner", Agent: "opencode"}); err != nil {
			t.Fatal(err)
		}
		return d, "owner"
	}
	i, err := d.CreateBenchmarkEventInterval("attempt", benchcontract.Runtime, benchcontract.RuntimeVersion, benchcontract.ContractVersion, time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(benchcontract.CollectorModeEnv, benchcontract.CollectorRequired)
	t.Setenv(benchcontract.SessionEnv, i.SessionID)
	t.Setenv(benchcontract.IntervalEnv, i.ID)
	t.Setenv(benchcontract.ContractEnv, benchcontract.ContractVersion)
	return d, i.SessionID
}

func assertDurableObservation(t *testing.T, row dbpkg.SessionTelemetry, want telemetry.Observation) {
	t.Helper()
	// Round-trip through the common JSON measurement representation, rather than
	// comparing the distinct database and normalizer Go types.
	data, err := json.Marshal(map[string]any{
		"session_id": row.SourceSessionID, "message_id": row.MessageID, "part_id": row.PartID,
		"ordinal": row.Ordinal, "reason": row.Reason, "cost": row.Cost,
		"tokens":   map[string]any{"input": row.UncachedInput, "output": row.Output, "reasoning": row.Reasoning, "cache_read": row.CacheRead, "cache_write": row.CacheWrite},
		"provider": row.Provider, "model": row.Model, "runtime": row.Runtime, "runtime_version": row.RuntimeVersion, "source": row.Source,
	})
	if err != nil {
		t.Fatal(err)
	}
	var got telemetry.Observation
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	want.Ordinal = row.Ordinal
	want.Source = telemetry.SourceEventHook
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("durable observation differs:\n got %s\nwant %+v", data, want)
	}
}

func TestTelemetryDurableSharedConformance(t *testing.T) {
	for _, test := range durableCases(t) {
		for _, required := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/required=%t", test.Name, required), func(t *testing.T) {
				d, owner := telemetryOwner(t, filepath.Join(t.TempDir(), "fixture.db"), required)
				var stdout, stderr bytes.Buffer
				want, err := opencode.DecodeStepEnded(test.Event, opencode.RuntimeVersion)
				if err != nil || want.Cost.State != test.State {
					t.Fatalf("cost state = %s err=%v", want.Cost.State, err)
				}
				data, err := json.Marshal(want)
				if err != nil {
					t.Fatal(err)
				}
				var input map[string]any
				if err := json.Unmarshal(data, &input); err != nil {
					t.Fatal(err)
				}
				input["ktx_session_id"], input["ordinal"] = owner, 1
				if data, err = json.Marshal(input); err != nil {
					t.Fatal(err)
				}
				_, err = telemetryLogic([]string{"record", "--ack"}, FormatJSON, bytes.NewReader(data), d, &stdout, &stderr)
				if (err == nil) != (!required || test.Required) {
					t.Fatalf("required=%t err=%v ack=%s", required, err, &stdout)
				}
				rows, err := d.ListSessionTelemetry(owner, 100)
				if err != nil || len(rows) != 1 {
					t.Fatalf("rows=%+v err=%v", rows, err)
				}
				assertDurableObservation(t, rows[0], want)
			})
		}
	}
}

func localTelemetryAdapter(t *testing.T, required bool) (root, binary, node, path string) {
	t.Helper()
	binary = os.Getenv("KTX_ADAPTER_CLI")
	if binary == "" {
		t.Skip("set KTX_ADAPTER_CLI to the locally built binary")
	}
	node = testjs.Runtime(t, "node", true)
	root = t.TempDir()
	testjs.WriteModulePackage(t, root)
	for _, key := range []string{"HOME", "XDG_DATA_HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME", "XDG_RUNTIME_DIR", "TMPDIR"} {
		p := filepath.Join(root, key)
		if err := os.Mkdir(p, 0o700); err != nil {
			t.Fatal(err)
		}
		t.Setenv(key, p)
	}
	if _, present := os.LookupEnv("KTX_DB"); present {
		t.Fatal("unset KTX_DB for local verification")
	}
	t.Setenv("KTX_SESSION_ID", "")
	t.Setenv("KTX_COLLECTION_ID", "")
	t.Setenv("PATH", filepath.Dir(binary)+string(os.PathListSeparator)+os.Getenv("PATH"))
	path = filepath.Join(os.Getenv("XDG_DATA_HOME"), "ktx", "ktx.db")
	d, _ := telemetryOwner(t, path, required)
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	testjs.WriteOpenCodePlugins(t, root)
	return
}

func runTelemetryDriver(t *testing.T, root, node, driver string) {
	t.Helper()
	path := filepath.Join(root, "driver.ts")
	if err := os.WriteFile(path, []byte(driver), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(node, testjs.DisableExperimentalWarning, path)
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("real adapter/CLI: %v\n%s", err, out)
	} else {
		t.Logf("%s", out)
	}
}

func TestTelemetryAdapterLocalConformance(t *testing.T) {
	for _, test := range durableCases(t) {
		for _, required := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/required=%t", test.Name, required), func(t *testing.T) {
				root, _, node, path := localTelemetryAdapter(t, required)
				event := test.JavaScript
				if event == "" {
					event = string(test.Event)
				}
				// The plugin keeps an incomplete measurement. The collector keeps it
				// too, and then stops.
				plugin := "./server.ts"
				if required {
					plugin = "./collector.ts"
				}
				driver := `import plugin from ` + strconv.Quote(plugin) + `
import host from "./host.ts"
const diagnostics: string[] = []
console.error = (message: any) => diagnostics.push(String(message))
const hooks = await host(plugin)
await hooks.emit(` + event + `)
await hooks.cleanup()
if (diagnostics.some((line) => line.includes("event recording failed")) !== ` + strconv.FormatBool(required && !test.Required) + `) throw new Error("incorrect measurement policy: " + diagnostics.join("\n"))
`
				runTelemetryDriver(t, root, node, driver)
				d, err := dbpkg.Open(path)
				if err != nil {
					t.Fatal(err)
				}
				defer d.Close()
				var owner string
				if err := d.DB().QueryRow(`SELECT session_id FROM session_telemetry`).Scan(&owner); err != nil {
					t.Fatal(err)
				}
				rows, err := d.ListSessionTelemetry(owner, 100)
				if err != nil || len(rows) != 1 {
					t.Fatalf("rows=%+v err=%v", rows, err)
				}
				want, err := opencode.DecodeStepEnded(test.Event, benchcontract.RuntimeVersion)
				if err != nil {
					t.Fatal(err)
				}
				assertDurableObservation(t, rows[0], want)
			})
		}
	}
}
