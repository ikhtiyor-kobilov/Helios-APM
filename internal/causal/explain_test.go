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

// A cause is said as its service recorded it, word for word, even when a
// network code in it has a sentence: the reader searches logs, code and the
// web with `connect ECONNREFUSED 10.0.3.9:4000`, not with words about it.
func TestExplainSaysTheCauseAsRecorded(t *testing.T) {
	got := Explain(ExplainInput{
		Subject: "billing-web",
		Cause: &model.ErrorCause{
			Service:       "api",
			Type:          "ECONNREFUSED",
			Message:       "connect ECONNREFUSED ?.?.?.?:?",
			SampleMessage: "connect ECONNREFUSED 10.0.3.9:4000",
			Plain:         &model.Phrase{Key: "say.failure.refused.at", Args: map[string]any{"target": "api:4000", "address": "10.0.3.9:4000"}},
			Share:         0.67,
		},
	})

	want := "67% of these errors come from api: connect ECONNREFUSED 10.0.3.9:4000."
	if len(got.Reasons) == 0 || got.Reasons[0] != want {
		t.Fatalf("reasons = %q, want first %q", got.Reasons, want)
	}
	if len(got.ReasonPhrases) == 0 || got.ReasonPhrases[0].Key != "say.reason.causedBy" {
		t.Errorf("phrases = %v, want say.reason.causedBy first", got.ReasonPhrases)
	}
}
