package experiment

import "encoding/json"

const (
	Baseline        = "baseline"
	Candidate       = "candidate"
	ColdObservation = "cold_observation"
	Warmup          = "warmup"
	MeasuredWarm    = "measured_warm"
)

var Sides = []string{Baseline, Candidate}

var AttemptStatuses = []string{"completed", "timeout", "failed", "unlinked", "invalid"}

const scoreEpsilon = 1.0e-9

type Task struct {
	ID               string   `json:"id" toml:"id"`
	Prompt           string   `json:"prompt" toml:"prompt"`
	FollowupPrompt   string   `json:"followup_prompt,omitempty" toml:"followup_prompt"`
	ExpectedOutput   *string  `json:"expected_output"`
	ExpectedFacts    []string `json:"expected_facts"`
	ScoringKind      string   `json:"scoring_kind"`
	MinimumToolCalls int      `json:"minimum_tool_calls" toml:"minimum_tool_calls"`
	Skill            string   `json:"skill,omitempty" toml:"skill"`
	TokenBand        []int    `json:"token_band,omitempty" toml:"token_band"`
	CorpusFiles      []string `json:"corpus_files" toml:"corpus_files"`
	WorkspaceMode    string   `json:"workspace_mode" toml:"workspace_mode"`
	QualityRisks     []string `json:"quality_risks,omitempty" toml:"quality_risks"`
	TaskFile         string   `json:"task_file,omitempty"`
}

type Score struct {
	Score                 float64          `json:"score"`
	FullPass              bool             `json:"full_pass"`
	AnswerMatchesExpected bool             `json:"answer_matches_expected"`
	FactsMatched          []string         `json:"facts_matched"`
	FactsMissed           []string         `json:"facts_missed"`
	FactsTotal            int              `json:"facts_total"`
	Phases                []ReadPhaseScore `json:"phases,omitempty"`
}

type ReadPhaseScore struct {
	File                  string `json:"file"`
	AnswerMatchesExpected bool   `json:"answer_matches_expected"`
	FullPass              bool   `json:"full_pass"`
}

type UsageEvidence struct {
	StepFinishEvents int `json:"step_finish_events"`
	TokensInEvents   int `json:"tokens_in_events"`
	TokensOutEvents  int `json:"tokens_out_events"`
	CostEvents       int `json:"cost_events"`
	CacheReadEvents  int `json:"cache_read_events"`
	CacheWriteEvents int `json:"cache_write_events"`
	ReasoningEvents  int `json:"reasoning_events"`
}

type Metrics struct {
	StreamComplete bool `json:"stream_complete"`
	Score
	ToolCallCount           int      `json:"tool_call_count"`
	TokensIn                *float64 `json:"tokens_in"`
	TokensOut               *float64 `json:"tokens_out"`
	Cost                    *float64 `json:"cost"`
	CacheRead               *float64 `json:"cache_read"`
	CacheWrite              *float64 `json:"cache_write"`
	Reasoning               *float64 `json:"reasoning"`
	EstimatedAPICost        *float64 `json:"estimated_api_cost"`
	estimatedAPICostReasons []string
	AnswerExcerpt           string        `json:"answer_excerpt"`
	UsageEvidence           UsageEvidence `json:"usage_evidence"`
	ModelSteps              []SourceEvent `json:"model_steps,omitempty"`
	sequence                *attemptSequence
	wrapperModelIdentities  []modelStepIdentity
}

type SessionLink struct {
	State           string   `json:"state"`
	NewSessionCount int      `json:"new_session_count"`
	NewSessionIDs   []string `json:"new_session_ids"`
}

type RecordedStreamLink struct {
	ID         string  `json:"id"`
	BenchRunID *string `json:"bench_run_id"`
}

type Attempt struct {
	SchemaVersion          int                   `json:"schema_version"`
	ExperimentID           string                `json:"experiment_id"`
	AttemptID              string                `json:"attempt_id"`
	Side                   string                `json:"side"`
	Role                   string                `json:"role,omitempty"`
	FirstArm               string                `json:"first_arm,omitempty"`
	ExecutionOrder         int                   `json:"execution_order,omitempty"`
	CacheControl           *CacheControlMetadata `json:"cache_control,omitempty"`
	PipelineID             string                `json:"pipeline_id"`
	Cycle                  int                   `json:"cycle"`
	Ordinal                int                   `json:"ordinal"`
	StartedAt              string                `json:"started_at"`
	EndedAt                string                `json:"ended_at"`
	Status                 string                `json:"status"`
	ProcessExitCode        int                   `json:"process_exit_code"`
	SessionLink            SessionLink           `json:"session_link"`
	SessionID              *string               `json:"session_id"`
	RuntimeEventIntervalID *string               `json:"runtime_event_interval_id,omitempty"`
	RecordedStreams        []RecordedStreamLink  `json:"recorded_streams"`
	RecordedStreamID       *string               `json:"recorded_stream_id"`
	BenchRunID             *string               `json:"bench_run_id"`
	Metrics
	ConfigSHA256             string            `json:"config_sha256"`
	RuntimeConfigSHA256      string            `json:"runtime_config_sha256,omitempty"`
	ReadDescriptionTreatment string            `json:"read_description_treatment,omitempty"`
	Artifacts                map[string]string `json:"artifacts"`
	ContentHashes            map[string]string `json:"content_hashes"`
	delivery                 *deliveryEvidence
	outcomes                 *attemptOutcomes
	calls                    *callAccounting
	validationReasons        []string
	readDefinitions          map[string]string
	readEpochs               map[string]bool
}

type modelStepIdentity struct {
	SessionID string
	MessageID string
	PartID    string
}

// UnmarshalJSON keeps model-step observations best effort. A malformed optional
// field is treated as unavailable without hiding errors in the attempt itself.
func (attempt *Attempt) UnmarshalJSON(data []byte) error {
	type plainAttempt Attempt
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	modelSteps := fields["model_steps"]
	delete(fields, "model_steps")
	withoutModelSteps, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	var decoded plainAttempt
	if err := json.Unmarshal(withoutModelSteps, &decoded); err != nil {
		return err
	}
	if len(modelSteps) > 0 {
		var observations []SourceEvent
		if json.Unmarshal(modelSteps, &observations) == nil && ValidateSourceEvents(observations) == nil {
			decoded.ModelSteps = observations
		}
	}
	*attempt = Attempt(decoded)
	return nil
}

type CacheControlMetadata struct {
	Mode            string `json:"mode,omitempty"`
	NamespaceSHA256 string `json:"namespace_sha256,omitempty"`
	Source          string `json:"source,omitempty"`
	Phase           string `json:"phase,omitempty"`
	ExecutionOrder  int    `json:"execution_order,omitempty"`
	IdleGapMS       int64  `json:"idle_gap_ms"`
	Model           string `json:"model,omitempty"`
	Provider        string `json:"provider,omitempty"`
	Variant         string `json:"variant,omitempty"`
	RuntimeVersion  string `json:"runtime_version,omitempty"`
}

type CacheControlManifest struct {
	Mode                  string            `json:"mode"`
	Source                string            `json:"source"`
	NamespaceSHA256       map[string]string `json:"namespace_sha256,omitempty"`
	WarmupCount           int               `json:"warmup_count"`
	IdleGapMS             int64             `json:"idle_gap_ms"`
	Model                 string            `json:"model,omitempty"`
	Provider              string            `json:"provider,omitempty"`
	Variant               string            `json:"variant,omitempty"`
	RuntimeVersion        string            `json:"runtime_version,omitempty"`
	TTFTAvailable         bool              `json:"ttft_available"`
	TTFTUnavailableReason string            `json:"ttft_unavailable_reason,omitempty"`
}

type PipelineMetadata struct {
	Path       string   `json:"path"`
	PipelineID string   `json:"pipeline_id"`
	SHA256     string   `json:"sha256"`
	Stages     []string `json:"stages"`
}

type MethodologyMetadata struct {
	Version string `json:"version"`
	ID      string `json:"id,omitempty"`
	Path    string `json:"path"`
	SHA256  string `json:"sha256"`
}

type InputMetadata struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Format string `json:"format"`
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

type PricingSnapshotMetadata struct {
	Path        string  `json:"path"`
	SHA256      string  `json:"sha256"`
	SourceURL   string  `json:"source_url"`
	RetrievedAt *string `json:"retrieved_at"`
	Provider    string  `json:"provider"`
	Model       string  `json:"model"`
}

type SnapshotMetadata struct {
	Path      string `json:"path"`
	SHA256    string `json:"sha256"`
	FileCount int    `json:"file_count"`
}

type RepositoryMetadata struct {
	Commit       *string          `json:"commit"`
	Dirty        *bool            `json:"dirty"`
	StatusSHA256 *string          `json:"status_sha256"`
	Snapshot     SnapshotMetadata `json:"snapshot"`
}

type Manifest struct {
	SchemaVersion           int                         `json:"schema_version"`
	ExperimentID            string                      `json:"experiment_id"`
	CreatedAt               string                      `json:"created_at"`
	Task                    Task                        `json:"task"`
	Model                   string                      `json:"model"`
	Variant                 *string                     `json:"variant,omitempty"`
	TargetValidPerPipeline  int                         `json:"target_valid_per_pipeline"`
	MaxAttempts             int                         `json:"max_attempts"`
	FirstArm                string                      `json:"first_arm,omitempty"`
	EstimatedCostLimit      *float64                    `json:"estimated_cost_limit,omitempty"`
	AttemptTimeout          string                      `json:"attempt_timeout"`
	TerminationGrace        string                      `json:"termination_grace"`
	PipelineExecutionPolicy map[string]any              `json:"pipeline_execution_policy"`
	Repository              RepositoryMetadata          `json:"repository"`
	Image                   map[string]string           `json:"image"`
	Identities              map[string]string           `json:"identities"`
	Pipelines               map[string]PipelineMetadata `json:"pipelines"`
	Methodology             MethodologyMetadata         `json:"methodology"`
	Inputs                  []InputMetadata             `json:"inputs,omitempty"`
	RuntimeConfig           *InputMetadata              `json:"runtime_config,omitempty"`
	ReadDescription         *ReadDescriptionMetadata    `json:"read_description,omitempty"`
	Pricing                 *PricingSnapshotMetadata    `json:"pricing,omitempty"`
	CacheControl            *CacheControlManifest       `json:"cache_control,omitempty"`
	OpenCodePlugin          *OpenCodePluginMetadata     `json:"opencode_plugin,omitempty"`
}

// OpenCodePluginMetadata identifies the ktx commit and OpenCode package an
// image ran. The package files are retained under Path.
type OpenCodePluginMetadata struct {
	Package  string   `json:"package"`
	Spec     string   `json:"spec"`
	Commit   string   `json:"commit"`
	Modified bool     `json:"modified"`
	SHA256   string   `json:"sha256"`
	Path     string   `json:"path"`
	Files    []string `json:"files"`
	// CheckedAgainst is empty when the image matched the repository commit. A
	// run without a ktx checkout records which identity of the ktx binary the
	// image matched instead: ktx_release or ktx_commit.
	CheckedAgainst string `json:"checked_against,omitempty"`
}
