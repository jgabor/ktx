package experiment

import (
	"testing"

	"github.com/jgabor/ktx/internal/db"
)

// An attempt's total input can pass a context tier that none of its model steps
// reached. Each step is priced at its own tier.
func TestEstimateAttemptPricesEachModelStep(t *testing.T) {
	price := db.Price{
		Input: 1, Output: 2, InputSet: true, OutputSet: true,
		ContextOver200K: &db.PriceRates{Input: 10, Output: 20, InputSet: true, OutputSet: true},
	}
	total, zero, output := 300_000.0, 0.0, 3_000.0
	step := SourceEvent{UncachedInput: MeasuredInteger(100_000), Output: MeasuredInteger(1_000), CacheRead: MeasuredInteger(0), CacheWrite: MeasuredInteger(0), Reasoning: MeasuredInteger(0)}
	attempt := Attempt{Metrics: Metrics{TokensIn: &total, TokensOut: &output, CacheRead: &zero, CacheWrite: &zero, Reasoning: &zero, ModelSteps: []SourceEvent{step, step, step}}}
	if got := estimateAttemptAPICost(attempt, &pricingSnapshot{Price: price}); got.Value == nil || *got.Value != 0.306 {
		t.Fatalf("estimate = %+v, want 0.306", got)
	}
	attempt.ModelSteps[1].Output = UnknownInteger()
	if got := estimateAttemptAPICost(attempt, &pricingSnapshot{Price: price}); got.Value != nil {
		t.Fatalf("an unmeasured step was priced: %v", *got.Value)
	}
}
