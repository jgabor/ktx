// Package opencode validates the OpenCode event shapes used for optional
// model-step telemetry, and names the OpenCode versions whose shapes and token
// accounting ktx supports.
package opencode

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jgabor/ktx/internal/telemetry"
)

const (
	Runtime = "opencode"
	// RuntimeVersion is the reviewed OpenCode 1 version. An observation whose
	// producer names no version carries it: only OpenCode 1 producers do that.
	RuntimeVersion = "1.18.5"
	// MinimumVersion2 is the oldest supported OpenCode 2 version. Every later
	// stable 2.x is accepted under the same accounting: uncached input, cache
	// read, and cache write are disjoint.
	MinimumVersion2 = "2.5.1"
)

var stableVersion = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

// parseVersion reads a stable release version. A prerelease, build, or
// development version is not one.
func parseVersion(version string) ([3]uint64, bool) {
	var parsed [3]uint64
	match := stableVersion.FindStringSubmatch(version)
	if match == nil {
		return parsed, false
	}
	for index := range parsed {
		value, err := strconv.ParseUint(match[index+1], 10, 32)
		if err != nil {
			return parsed, false
		}
		parsed[index] = value
	}
	return parsed, true
}

// IsVersion2 reports whether version is a supported OpenCode 2 release.
func IsVersion2(version string) bool {
	parsed, ok := parseVersion(version)
	minimum, _ := parseVersion(MinimumVersion2)
	return ok && parsed[0] == minimum[0] && slices.Compare(parsed[:], minimum[:]) >= 0
}

// SupportedVersion reports whether ktx accepts telemetry labeled with version.
func SupportedVersion(version string) bool {
	return version == RuntimeVersion || IsVersion2(version)
}

// VersionFromCLI returns the version `opencode --version` printed: a bare
// version from OpenCode 1, or "opencode v" and a version from OpenCode 2.
func VersionFromCLI(output string) string {
	return strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(output), "opencode "), "v")
}

// ToolName returns the name ktx records for an OpenCode 2 tool. OpenCode 2
// renamed the shell tool from bash to shell; ktx keeps one name, so routes and
// statistics cover both.
func ToolName(name string) string {
	if name == "shell" {
		return "bash"
	}
	return name
}

var (
	ErrInvalid     = errors.New("invalid OpenCode telemetry event")
	ErrUnsupported = errors.New("unsupported OpenCode telemetry event")
	ErrDuplicate   = errors.New("duplicate OpenCode telemetry event")
)

// Collector retains first observations until persistence acknowledges them.
// Calls, including persistence, are serialized; retries require redelivery.
type Collector struct {
	version  string
	mu       sync.Mutex
	observed map[telemetry.Key]*delivery
	next     uint64
}

type delivery struct {
	evidence   string
	payload    []byte
	capturedAt string
	accepted   bool
}

// NewCollector returns a collector that labels observations with version, the
// OpenCode version that produces them.
func NewCollector(version string) *Collector {
	return &Collector{
		version:  version,
		observed: make(map[telemetry.Key]*delivery),
	}
}

// CollectStream persists one OpenCode JSONL step_finish record from the
// wrapper. A nil persistence error acknowledges durable acceptance, including an
// exact database duplicate. Failed or uncertain writes retain the first payload
// and observation time. The callback must not reenter the collector.
func (c *Collector) CollectStream(data []byte, persist func(*telemetry.Observation, string) error) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	observation, err := DecodeStreamModelStep(data)
	if err != nil {
		return err
	}
	observation.Source = telemetry.SourceWrapperStream
	return c.accept(observation, persist)
}

func (c *Collector) accept(observation telemetry.Observation, persist func(*telemetry.Observation, string) error) error {
	observation.RuntimeVersion = c.version
	evidence, err := json.Marshal(observation)
	if err != nil {
		return err
	}
	prior := c.observed[observation.Key]
	if prior != nil {
		if prior.evidence != string(evidence) {
			return invalid("conflicting model-step redelivery")
		}
		if prior.accepted {
			return ErrDuplicate
		}
	} else {
		c.next++
		observation.Ordinal = c.next
		payload, err := json.Marshal(observation)
		if err != nil {
			return err
		}
		prior = &delivery{evidence: string(evidence), payload: payload, capturedAt: time.Now().UTC().Format(time.RFC3339Nano)}
		c.observed[observation.Key] = prior
	}
	// Decode a fresh copy so a failed callback cannot mutate retained evidence.
	var retained telemetry.Observation
	if err := json.Unmarshal(prior.payload, &retained); err != nil {
		return err
	}
	if err := persist(&retained, prior.capturedAt); err != nil {
		return err
	}
	prior.accepted = true
	return nil
}

// DecodeStepEnded validates one OpenCode 2 session.step.ended event. Its part ID
// is the one `opencode run --format json` prints for the same step.
func DecodeStepEnded(data []byte, version string) (telemetry.Observation, error) {
	var event struct {
		ID   string          `json:"id"`
		Type string          `json:"type"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(data, &event); err != nil {
		return telemetry.Observation{}, invalid("malformed JSON")
	}
	if event.Type != "session.step.ended" {
		return telemetry.Observation{}, fmt.Errorf("%w: type %q", ErrUnsupported, event.Type)
	}
	suffix, ok := strings.CutPrefix(event.ID, "evt_")
	if !ok || suffix == "" {
		return telemetry.Observation{}, invalid("id must be an event ID")
	}
	step, err := object(event.Data, "data")
	if err != nil {
		return telemetry.Observation{}, err
	}
	observation, err := normalizeStep(step, "data", "assistantMessageID", "finish")
	if err != nil {
		return telemetry.Observation{}, err
	}
	observation.PartID, observation.RuntimeVersion = "prt_"+suffix, version
	return observation, nil
}

// DecodeStreamModelStep normalizes the wrapper's OpenCode JSONL envelope.
func DecodeStreamModelStep(data []byte) (telemetry.Observation, error) {
	var event struct {
		Type string          `json:"type"`
		Part json.RawMessage `json:"part"`
	}
	if err := json.Unmarshal(data, &event); err != nil {
		return telemetry.Observation{}, invalid("malformed JSON")
	}
	if event.Type != "step_finish" {
		return telemetry.Observation{}, fmt.Errorf("%w: type %q", ErrUnsupported, event.Type)
	}
	part, err := object(event.Part, "part")
	if err != nil {
		return telemetry.Observation{}, err
	}
	observation, err := normalizePart(part, "part")
	if err != nil {
		return telemetry.Observation{}, err
	}
	provider, providerOK := optionalString(part["provider"])
	model, modelOK := optionalString(part["model"])
	if providerOK && modelOK {
		observation.Provider = stringPtr(provider)
		observation.Model = stringPtr(model)
	}
	return observation, nil
}

func normalizePart(part map[string]json.RawMessage, path string) (telemetry.Observation, error) {
	partType, err := requiredString(part["type"], path+".type")
	if err != nil {
		return telemetry.Observation{}, err
	}
	if partType != "step-finish" {
		return telemetry.Observation{}, fmt.Errorf("%w: part type %q", ErrUnsupported, partType)
	}
	observation, err := normalizeStep(part, path, "messageID", "reason")
	if err != nil {
		return telemetry.Observation{}, err
	}
	observation.PartID, err = requiredString(part["id"], path+".id")
	if err != nil {
		return telemetry.Observation{}, err
	}
	return observation, nil
}

// normalizeStep reads the fields both step shapes share. OpenCode names the
// message and the finish reason differently in each.
func normalizeStep(step map[string]json.RawMessage, path, messageField, reasonField string) (telemetry.Observation, error) {
	observation := telemetry.Observation{Runtime: Runtime, RuntimeVersion: RuntimeVersion}
	var err error
	if observation.SessionID, err = requiredString(step["sessionID"], path+".sessionID"); err != nil {
		return telemetry.Observation{}, err
	}
	if observation.MessageID, err = requiredString(step[messageField], path+"."+messageField); err != nil {
		return telemetry.Observation{}, err
	}
	if observation.Reason, err = requiredString(step[reasonField], path+"."+reasonField); err != nil {
		return telemetry.Observation{}, err
	}
	tokens, tokensState := objectState(step["tokens"])
	cache, cacheState := childObjectState(tokens, tokensState, "cache")
	observation.Cost = telemetry.DecodeCostMeasurement(step["cost"], telemetry.MeasurementMeasured)
	observation.Tokens = telemetry.Tokens{
		Input:      telemetry.DecodeIntegerMeasurement(tokens["input"], tokensState),
		Output:     telemetry.DecodeIntegerMeasurement(tokens["output"], tokensState),
		Reasoning:  telemetry.DecodeIntegerMeasurement(tokens["reasoning"], tokensState),
		CacheRead:  telemetry.DecodeIntegerMeasurement(cache["read"], cacheState),
		CacheWrite: telemetry.DecodeIntegerMeasurement(cache["write"], cacheState),
	}
	return observation, nil
}

func object(raw json.RawMessage, name string) (map[string]json.RawMessage, error) {
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return nil, invalid("missing " + name)
	}
	var value map[string]json.RawMessage
	if err := json.Unmarshal(raw, &value); err != nil || value == nil {
		return nil, invalid(name + " must be an object")
	}
	return value, nil
}

func objectState(raw json.RawMessage) (map[string]json.RawMessage, telemetry.MeasurementState) {
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, telemetry.MeasurementUnknown
	}
	var value map[string]json.RawMessage
	if json.Unmarshal(raw, &value) != nil || value == nil {
		return nil, telemetry.MeasurementMalformed
	}
	return value, telemetry.MeasurementMeasured
}

func childObjectState(parent map[string]json.RawMessage, state telemetry.MeasurementState, key string) (map[string]json.RawMessage, telemetry.MeasurementState) {
	if state != telemetry.MeasurementMeasured {
		return nil, state
	}
	return objectState(parent[key])
}

func optionalString(raw json.RawMessage) (string, bool) {
	var value string
	if len(raw) == 0 || json.Unmarshal(raw, &value) != nil || strings.TrimSpace(value) == "" {
		return "", false
	}
	return value, true
}

func requiredString(raw json.RawMessage, name string) (string, error) {
	var value string
	if len(raw) == 0 || json.Unmarshal(raw, &value) != nil || strings.TrimSpace(value) == "" {
		return "", invalid(name + " must be a non-blank string")
	}
	return value, nil
}

func invalid(detail string) error { return fmt.Errorf("%w: %s", ErrInvalid, detail) }

func stringPtr(value string) *string { return &value }
