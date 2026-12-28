package experiment

import (
	"fmt"
	"strings"
)

func ValidateExperiment(experimentDir string) (map[string]any, error) {
	a, err := openArchive(experimentDir)
	if err != nil {
		return nil, err
	}
	defer a.Close()
	manifest, attempts, divergences, err := loadExperimentEvidence(a)
	if err != nil {
		return nil, err
	}
	actualSummary, err := a.readFile("summary.json")
	if err != nil {
		return nil, err
	}
	_, err = DecodeSummary(actualSummary)
	if err != nil {
		return nil, err
	}
	pricing, err := a.preparePricingEvidence(manifest)
	if err != nil {
		return nil, err
	}
	attempts = estimateAttempts(attempts, pricing)
	methodologyVersion := manifest.Methodology.Version
	cacheAware := cacheAwareMethodology(methodologyVersion)
	seen := map[string]bool{}
	checks := []map[string]any{}
	valid := true
	for _, attempt := range attempts {
		attemptValid := true
		reasons := append([]string(nil), attempt.validationReasons...)
		if auxiliaryOutcomeIncomplete(manifest, attempt) {
			reasons = nil
		}
		if attempt.AttemptID == "" || seen[attempt.AttemptID] {
			attemptValid = false
			reasons = append(reasons, "missing or duplicate attempt_id")
		}
		seen[attempt.AttemptID] = true
		if attempt.Side != Baseline && attempt.Side != Candidate {
			attemptValid = false
			reasons = append(reasons, "invalid side")
		}
		if len(reasons) > 0 {
			attemptValid = false
		}
		if !attemptValid {
			valid = false
		}
		check := map[string]any{"attempt_id": attempt.AttemptID, "valid": attemptValid, "reasons": reasons}
		if gaps := modelStepEvidenceGaps(attempt.ModelSteps); len(gaps) > 0 {
			check["evidence_gaps"] = gaps
		}
		checks = append(checks, check)
	}
	expectedSummaryValue := BuildSummary(manifest, attempts)
	expectedSummary, err := MarshalJSON(expectedSummaryValue)
	if err != nil {
		return nil, err
	}
	summaryMatches := string(expectedSummary) == string(actualSummary)
	if !summaryMatches {
		valid = false
	}
	counts := CountValidForMethodology(attempts, manifest.Task.MinimumToolCalls, methodologyVersion)
	targetMet := counts[Baseline] >= manifest.TargetValidPerPipeline && counts[Candidate] >= manifest.TargetValidPerPipeline
	if !targetMet {
		valid = false
	}
	methodologyReasons := []string{}
	if cacheAware {
		methodologyReasons = validateCacheAwareEvidence(manifest, attempts, pricing, actualSummary, counts)
		if len(methodologyReasons) > 0 {
			valid = false
		}
	}
	report := map[string]any{
		"schema_version": 1, "experiment_id": manifest.ExperimentID, "valid": valid,
		"summary_structural_valid": true, "summary_structural_reason": nil,
		"summary_byte_match": summaryMatches, "target_met": targetMet,
		"valid_counts": counts, "attempt_checks": checks,
		"projection_divergences": divergences,
		"plugin_identity":        pluginIdentityLabel(manifest),
	}
	if !targetMet {
		report["target_reason"] = "target_valid_per_pipeline_unmet"
	}
	if cacheAware {
		report["methodology_reasons"] = methodologyReasons
	}
	if supportsPromptCacheTokenHitRate(manifest) {
		report[promptCacheTokenHitRateField] = expectedSummaryValue[promptCacheTokenHitRateField]
		report[promptCacheTokenHitRateComparisonField] = expectedSummaryValue[promptCacheTokenHitRateComparisonField]
		report[promptCacheTokenHitRateStatementAuthorizationField] = expectedSummaryValue[promptCacheTokenHitRateStatementAuthorizationField]
		report[pipelineCostGuardField] = expectedSummaryValue[pipelineCostGuardField]
		report["accepted"] = expectedSummaryValue["accepted"]
		report["acceptance_reasons"] = expectedSummaryValue["acceptance_reasons"]
	}
	return report, nil
}

func (a *archive) validateInputs(inputs []InputMetadata) error {
	seen := make(map[string]bool)
	for _, input := range inputs {
		key := input.Kind + "\x00" + input.ID
		if input.ID == "" || input.Format == "" || input.Path == "" || seen[key] {
			return fmt.Errorf("invalid or duplicate retained input %q", input.ID)
		}
		seen[key] = true
		hash, err := a.hash(input.Path)
		if unsafeArchiveAccess(err) {
			return err
		}
		if err != nil || hash != input.SHA256 {
			return fmt.Errorf("retained input hash mismatch %s %q", input.Kind, input.ID)
		}
	}
	return nil
}

func validateCacheAwareEvidence(manifest Manifest, attempts []Attempt, pricing *pricingSnapshot, summaryData []byte, counts map[string]int) []string {
	reasons := []string{}
	summary, err := DecodeSummary(summaryData)
	if err != nil {
		return append(reasons, err.Error())
	}
	methodologyLabel := manifest.Methodology.Version
	if methodologyLabel == promptCacheTokenHitRateMethodologyVersion && !supportsPromptCacheTokenHitRate(manifest) {
		reasons = append(reasons, "prompt-cache methodology requires its pinned runtime identity")
	}
	expectedSchema := float64(5)
	if supportsRecoveryAwareComparison(manifest) {
		expectedSchema = 7
	}
	if schema := float64(summary.SchemaVersion()); schema != expectedSchema {
		reasons = append(reasons, fmt.Sprintf("%s summary schema_version must be %.0f", methodologyLabel, expectedSchema))
	}
	if manifest.Pricing == nil || pricing == nil {
		reasons = append(reasons, methodologyLabel+" pricing snapshot is required")
	}
	provider, model, modelErr := splitModel(manifest.Model)
	if modelErr != nil {
		reasons = append(reasons, "manifest model must be provider/name")
	}
	if manifest.Pricing != nil && modelErr == nil && (manifest.Pricing.Provider != provider || manifest.Pricing.Model != model) {
		reasons = append(reasons, "pricing metadata does not match manifest model")
	}
	if pricing != nil && modelErr == nil && (pricing.Provider != provider || pricing.Model != model) {
		reasons = append(reasons, "pricing snapshot does not match manifest model")
	}
	control := manifest.CacheControl
	if control == nil {
		return append(reasons, methodologyLabel+" cache_control manifest metadata is required")
	}
	controlIssues := retainedCacheControlIssues(control)
	if hasRetainedCacheControlIssue(controlIssues, cacheControlInvalidMode) {
		reasons = append(reasons, "invalid cache control mode")
	}
	if hasRetainedCacheControlIssue(controlIssues, cacheControlInvalidSource) {
		reasons = append(reasons, "invalid cache control source")
	}
	if hasRetainedCacheControlIssue(controlIssues, cacheControlObservedSource) {
		reasons = append(reasons, "observed cache control source must be unavailable")
	}
	if hasRetainedCacheControlIssue(controlIssues, cacheControlIsolatedSource) {
		reasons = append(reasons, "isolated cache control requires an adapter source")
	}
	if control.WarmupCount < 0 {
		reasons = append(reasons, "warmup count must be non-negative")
	}
	if manifest.TargetValidPerPipeline <= 0 {
		reasons = append(reasons, methodologyLabel+" target valid per pipeline must be positive")
	}
	if modelErr == nil && (control.Model != manifest.Model || control.Provider != provider) {
		reasons = append(reasons, "cache control model/provider does not match manifest")
	}
	variant := ""
	if manifest.Variant != nil {
		variant = *manifest.Variant
	}
	if control.Variant != variant {
		reasons = append(reasons, "cache control variant does not match manifest")
	}
	if manifest.Identities["opencode"] == "" {
		reasons = append(reasons, "manifest OpenCode runtime identity is required")
	} else if control.RuntimeVersion != manifest.Identities["opencode"] {
		reasons = append(reasons, "cache control runtime version does not match manifest identity")
	}
	if hasRetainedCacheControlIssue(controlIssues, cacheControlRuntimeIsolationMismatch) {
		reasons = append(reasons, "retained runtime-adapter isolation metadata requires OpenCode 1.18.0")
	}
	if control.Mode == "observed" && len(control.NamespaceSHA256) != 0 {
		reasons = append(reasons, "observed cache control must not retain namespace hashes")
	}
	if control.Mode == "isolated" {
		if len(control.NamespaceSHA256) != len(Sides) {
			reasons = append(reasons, "isolated cache control requires exactly one namespace hash per side")
		}
		for _, side := range Sides {
			if !isLowerSHA256(control.NamespaceSHA256[side]) {
				reasons = append(reasons, fmt.Sprintf("isolated %s manifest namespace hash must be 64 lowercase hexadecimal characters", side))
			}
		}
	}
	phaseCounts := map[string]map[string]int{ColdObservation: {Baseline: 0, Candidate: 0}, Warmup: {Baseline: 0, Candidate: 0}, MeasuredWarm: {Baseline: 0, Candidate: 0}}
	executionOrders := map[int]bool{}
	for _, attempt := range attempts {
		if !auxiliaryOutcomeIncomplete(manifest, attempt) {
			for _, reason := range attempt.validationReasons {
				reasons = append(reasons, fmt.Sprintf("attempt %s: %s", attempt.AttemptID, reason))
			}
		}
		if attempt.ExperimentID != manifest.ExperimentID {
			reasons = append(reasons, fmt.Sprintf("attempt %s experiment id does not match manifest", attempt.AttemptID))
		}
		if pipeline, ok := manifest.Pipelines[attempt.Side]; ok && (attempt.PipelineID != pipeline.PipelineID || attempt.ConfigSHA256 != pipeline.SHA256) {
			reasons = append(reasons, fmt.Sprintf("attempt %s pipeline metadata does not match manifest", attempt.AttemptID))
		}
		if _, ok := phaseCounts[attempt.Role]; !ok {
			reasons = append(reasons, fmt.Sprintf("attempt %s has missing or invalid role", attempt.AttemptID))
			continue
		}
		phaseCounts[attempt.Role][attempt.Side]++
		metadata := attempt.CacheControl
		if metadata == nil {
			reasons = append(reasons, fmt.Sprintf("attempt %s is missing cache metadata", attempt.AttemptID))
			continue
		}
		if metadata.Mode != control.Mode || metadata.Source != control.Source || metadata.Phase != attempt.Role {
			reasons = append(reasons, fmt.Sprintf("attempt %s cache mode/source/phase does not match manifest", attempt.AttemptID))
		}
		if metadata.Model != control.Model || metadata.Provider != control.Provider || metadata.Variant != control.Variant || metadata.RuntimeVersion != control.RuntimeVersion || metadata.IdleGapMS != control.IdleGapMS {
			reasons = append(reasons, fmt.Sprintf("attempt %s cache identity metadata does not match manifest", attempt.AttemptID))
		}
		if metadata.ExecutionOrder <= 0 || executionOrders[metadata.ExecutionOrder] {
			reasons = append(reasons, fmt.Sprintf("attempt %s has invalid execution order", attempt.AttemptID))
		} else {
			executionOrders[metadata.ExecutionOrder] = true
		}
		if control.Mode == "isolated" {
			expected := control.NamespaceSHA256[attempt.Side]
			if !isLowerSHA256(metadata.NamespaceSHA256) {
				reasons = append(reasons, fmt.Sprintf("attempt %s namespace hash must be 64 lowercase hexadecimal characters", attempt.AttemptID))
			}
			if metadata.NamespaceSHA256 != expected {
				reasons = append(reasons, fmt.Sprintf("attempt %s namespace hash does not match its side", attempt.AttemptID))
			}
		} else if control.Mode == "observed" && metadata.NamespaceSHA256 != "" {
			reasons = append(reasons, fmt.Sprintf("observed attempt %s must not retain a namespace hash", attempt.AttemptID))
		}
	}
	for _, side := range Sides {
		if phaseCounts[ColdObservation][side] != 1 {
			reasons = append(reasons, fmt.Sprintf("%s must have one cold_observation", side))
		}
		if phaseCounts[Warmup][side] != control.WarmupCount {
			reasons = append(reasons, fmt.Sprintf("%s warmup count does not match manifest", side))
		}
		if phaseCounts[MeasuredWarm][side] == 0 {
			reasons = append(reasons, fmt.Sprintf("%s must have measured_warm attempts", side))
		}
	}
	if control.Mode == "isolated" {
		baselineHash, candidateHash := control.NamespaceSHA256[Baseline], control.NamespaceSHA256[Candidate]
		if baselineHash == "" || candidateHash == "" {
			reasons = append(reasons, "isolated namespace hashes are required for both sides")
		} else if baselineHash == candidateHash {
			reasons = append(reasons, "isolated namespace hashes must differ across sides")
		}
	}
	if summary != nil {
		for _, side := range Sides {
			pipeline, _ := summary.Pipeline(side)
			if value, ok := pipeline["valid_count"].(float64); !ok || int(value) != counts[side] {
				reasons = append(reasons, fmt.Sprintf("%s summary valid_count does not match measured target predicate", side))
			}
		}
	} else {
		reasons = append(reasons, "summary pipelines are missing")
	}
	return reasons
}

func auxiliaryOutcomeIncomplete(manifest Manifest, attempt Attempt) bool {
	return supportsRecoveryAwareComparison(manifest) && attempt.Role != MeasuredWarm &&
		len(attempt.validationReasons) == 1 && attempt.validationReasons[0] == "schema 3 wrapper and event-hook model-step counts do not match"
}

func isLowerSHA256(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, char := range value {
		if (char < '0' || char > '9') && (char < 'a' || char > 'f') {
			return false
		}
	}
	return true
}

func RequireValidExperiment(experimentDir string) (map[string]any, error) {
	report, err := ValidateExperiment(experimentDir)
	if err != nil {
		return nil, err
	}
	if valid, _ := report["valid"].(bool); !valid {
		return report, fmt.Errorf("experiment validation failed")
	}
	return report, nil
}

// ValidationFailures says in words why a ValidateExperiment report is not valid.
func ValidationFailures(report map[string]any) []string {
	var failures []string
	if met, _ := report["target_met"].(bool); !met {
		failures = append(failures, "target not met; too few valid measured attempts")
	}
	if match, _ := report["summary_byte_match"].(bool); !match {
		failures = append(failures, "summary.json does not match the retained evidence")
	}
	checks, _ := report["attempt_checks"].([]map[string]any)
	invalid := 0
	for _, check := range checks {
		if valid, _ := check["valid"].(bool); !valid {
			invalid++
		}
	}
	if invalid > 0 {
		failures = append(failures, fmt.Sprintf("%d of %d attempts failed their checks", invalid, len(checks)))
	}
	if reasons, _ := report["methodology_reasons"].([]string); len(reasons) > 0 {
		failures = append(failures, "methodology: "+strings.Join(reasons, ", "))
	}
	if len(failures) == 0 {
		failures = append(failures, "the report on stdout lists the reasons")
	}
	return failures
}
