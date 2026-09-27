package causal

import (
	"strings"
	"testing"

	"github.com/helios-io/helios/internal/model"
)

// A latency measured in nanoseconds reads as a duration, and when every
// dependency is a database the general figure and the database figure are the
// same number: it is said once.
func TestExplainSaysADurationOnceAndInItsUnit(t *testing.T) {
	measure := func(name string) model.DNAMeasure {
		return model.DNAMeasure{Name: name, Unit: "ns", Baseline: 5_000_000, Current: 350_000_000, Changed: true}
	}
	got := Explain(ExplainInput{
		Subject: "postgresql",
		DNA: &model.ServiceDNA{Measures: []model.DNAMeasure{
			measure("dependency latency"), measure("database latency"),
		}},
	})

	latency := 0
	for _, r := range got.Reasons {
		if strings.Contains(r, "latency changed") {
			latency++
			if !strings.Contains(r, "from 5ms to 350ms") {
				t.Errorf("reason %q, want the durations written as durations", r)
			}
		}
	}
	if latency != 1 {
		t.Errorf("latency reasons = %d, want 1: %v", latency, got.Reasons)
	}
}
