package opencode

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"sync"
	"testing"

	"github.com/jgabor/ktx/internal/telemetry"
)

func TestContractFixtures(t *testing.T) {
	data, err := os.ReadFile("testdata/contract_cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name     string   `json:"name"`
		Accepted bool     `json:"accepted"`
		Rules    []string `json:"rules"`
		Payload  string   `json:"payload"`
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	type coverage struct{ accepted, rejected bool }
	covered := make(map[string]coverage)
	for _, test := range cases {
		t.Run(test.Name, func(t *testing.T) {
			if len(test.Rules) == 0 {
				t.Fatal("fixture does not identify a contract rule")
			}
			_, err := DecodeStepEnded([]byte(test.Payload), "2.6.7")
			if test.Accepted && err != nil {
				t.Fatalf("accepted fixture rejected: %v", err)
			}
			if !test.Accepted && err == nil {
				t.Fatal("rejected fixture accepted")
			}
			for _, rule := range test.Rules {
				state := covered[rule]
				state.accepted = state.accepted || test.Accepted
				state.rejected = state.rejected || !test.Accepted
				covered[rule] = state
			}
		})
	}
	for rule, state := range covered {
		if measurementRule(rule) {
			if !state.accepted {
				t.Errorf("measurement rule %q has no accepted case", rule)
			}
			continue
		}
		if !state.accepted || !state.rejected {
			t.Errorf("rule %q coverage = accepted:%t rejected:%t, want both", rule, state.accepted, state.rejected)
		}
	}
}

func TestCollectorDurableRetryAndOverlappingCallbacks(t *testing.T) {
	c := NewCollector(RuntimeVersion)
	event := modelStep("prt_1", "msg_1", 1, 2)
	failure := errors.New("uncertain persistence")
	var first []byte
	var capturedAt string
	err := c.CollectStream(event, func(observation *telemetry.Observation, at string) error {
		first, _ = json.Marshal(observation)
		capturedAt = at
		// A callback does not own the retained first observation.
		*observation.Tokens.CacheRead.Value = 999
		return failure
	})
	if !errors.Is(err, failure) {
		t.Fatal(err)
	}
	if err := c.CollectStream(modelStep("prt_1", "msg_1", 9, 9), nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("conflict = %v", err)
	}
	var wg sync.WaitGroup
	var calls int
	for range 16 {
		wg.Go(func() {
			err := c.CollectStream(event, func(observation *telemetry.Observation, at string) error {
				calls++ // Callback serialization is part of the collector contract.
				data, _ := json.Marshal(observation)
				if !bytes.Equal(data, first) || at != capturedAt {
					t.Errorf("retry changed first evidence: %s at %s", data, at)
				}
				return nil
			})
			if err != nil && !errors.Is(err, ErrDuplicate) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if calls != 1 {
		t.Fatalf("persistence calls = %d, want one", calls)
	}
}

func measurementRule(rule string) bool {
	switch rule {
	case "cost", "tokens", "input", "output", "reasoning", "cache", "cache_read", "cache_write":
		return true
	default:
		return false
	}
}

func TestCollectorDeduplicatesAndOrders(t *testing.T) {
	collector := &testCollector{NewCollector(RuntimeVersion)}
	first := modelStep("prt_1", "msg_1", 1, 2)
	observation, err := collector.Add(first)
	if err != nil || observation.Ordinal != 1 || observation.Provider != nil || observation.Model != nil {
		t.Fatalf("first observation = %#v, %v", observation, err)
	}
	if _, err := collector.Add(first); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("duplicate error = %v, want ErrDuplicate", err)
	}
	if _, err := collector.Add(modelStep("prt_1", "msg_1", 9, 9)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("changed duplicate error = %v, want ErrInvalid", err)
	}
	if _, err := collector.Add([]byte(`{"type":"text","part":{}}`)); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("unsupported error = %v, want ErrUnsupported", err)
	}
	second, err := collector.Add(modelStep("prt_2", "msg_2", 12, 3))
	if err != nil || second.Ordinal != 2 {
		t.Fatalf("second observation = %#v, %v", second, err)
	}
}

// Normalization-only tests explicitly acknowledge their in-memory sink.
type testCollector struct{ *Collector }

func (c *testCollector) Add(data []byte) (*telemetry.Observation, error) {
	var result *telemetry.Observation
	err := c.CollectStream(data, func(observation *telemetry.Observation, _ string) error {
		result = observation
		return nil
	})
	return result, err
}

// One OpenCode 2 step reaches ktx as a plugin event and as a line of the JSON
// stream. Both must give the same record.
func TestEventAndStreamStepsNormalizeWithParity(t *testing.T) {
	for name, measurements := range map[string]string{
		"measured":   `"cost":0.25,"tokens":{"input":10,"output":5,"reasoning":0,"cache":{"read":2,"write":7}}`,
		"incomplete": `"cost":null,"tokens":{"input":0,"output":"bad","cache":{"read":null,"write":4}}`,
		"absent":     `"cost":-1`,
	} {
		event, err := DecodeStepEnded([]byte(`{"id":"evt_1","type":"session.step.ended","data":{"sessionID":"ses_1","assistantMessageID":"msg_1","finish":"stop",`+measurements+`}}`), RuntimeVersion)
		if err != nil {
			t.Fatal(err)
		}
		stream, err := DecodeStreamModelStep([]byte(`{"type":"step_finish","part":{"id":"prt_1","sessionID":"ses_1","messageID":"msg_1","type":"step-finish","reason":"stop",` + measurements + `}}`))
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(event, stream) {
			t.Errorf("%s step differs:\n event %#v\nstream %#v", name, event, stream)
		}
	}
	if _, err := DecodeStreamModelStep([]byte(`{"type":"step_finish","part":{"type":"step-finish"}}`)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("incomplete stream step error = %v, want ErrInvalid", err)
	}
}

func modelStep(partID, messageID string, read, write int64) []byte {
	return fmt.Appendf(nil, `{"type":"step_finish","part":{"id":%q,"sessionID":"ses_1","messageID":%q,"type":"step-finish","reason":"stop","cost":0,"tokens":{"input":1,"output":1,"reasoning":0,"cache":{"read":%d,"write":%d}}}}`, partID, messageID, read, write)
}

func TestSupportedVersion(t *testing.T) {
	for version, want := range map[string]bool{
		"1.18.5": true, "2.5.1": true, "2.6.7": true, "2.10.0": true,
		"1.18.4": false, "1.19.6": false, "2.5.0": false, "3.0.0": false,
		"2.6.7-beta.1": false, "2.6": false, "v2.6.7": false, "0.0.0-dev": false, "": false,
		"2.06.7": false, "2.99999999999.0": false,
	} {
		if got := SupportedVersion(version); got != want {
			t.Errorf("SupportedVersion(%q) = %t, want %t", version, got, want)
		}
	}
}

func TestVersionFromCLI(t *testing.T) {
	for output, want := range map[string]string{
		"1.18.5\n": "1.18.5", "opencode v2.6.7\n": "2.6.7", "": "",
	} {
		if got := VersionFromCLI(output); got != want {
			t.Errorf("VersionFromCLI(%q) = %q, want %q", output, got, want)
		}
	}
}

func TestCollectorLabelsStreamStepsWithItsVersion(t *testing.T) {
	collector := NewCollector("2.6.7")
	line := `{"type":"step_finish","timestamp":1,"sessionID":"ses_1","part":{"id":"prt_1","sessionID":"ses_1","messageID":"msg_1","type":"step-finish","reason":"stop","cost":0.5,"tokens":{"input":10,"output":2,"reasoning":1,"cache":{"read":90,"write":0}}}}`
	var got telemetry.Observation
	if err := collector.CollectStream([]byte(line), func(observation *telemetry.Observation, _ string) error {
		got = *observation
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got.RuntimeVersion != "2.6.7" || *got.Tokens.CacheRead.Value != 90 {
		t.Fatalf("observation = %+v", got)
	}
}
