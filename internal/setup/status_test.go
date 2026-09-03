package setup_test

import (
	"testing"
	"time"

	"github.com/helios-io/helios/internal/ingest"
	"github.com/helios-io/helios/internal/setup"
)

func at(minutes int) time.Time {
	return time.Date(2026, 9, 3, 12, minutes, 0, 0, time.UTC)
}

func TestDiagnose(t *testing.T) {
	cases := []struct {
		name     string
		evidence setup.Evidence
		want     setup.State
	}{
		{
			name:     "nothing at all",
			evidence: setup.Evidence{Service: "checkout"},
			want:     setup.StateWaiting,
		},
		{
			name: "spans in the store",
			evidence: setup.Evidence{Service: "checkout", Spans: 12,
				Summaries: []ingest.Summary{{Service: "checkout", Outcome: ingest.OutcomeAccepted, Events: 3}}},
			want: setup.StateConnected,
		},
		{
			name: "accepted but not yet queryable",
			evidence: setup.Evidence{Service: "checkout",
				Summaries: []ingest.Summary{{Service: "checkout", Outcome: ingest.OutcomeAccepted, Events: 3}}},
			want: setup.StateConnected,
		},
		{
			name: "the key is being refused",
			evidence: setup.Evidence{Service: "checkout",
				Summaries: []ingest.Summary{{Outcome: ingest.OutcomeAuthRejected, Events: 5, Detail: "the key is unknown", LastAt: at(1)}}},
			want: setup.StateKeyRejected,
		},
		{
			name: "the payload is unreadable",
			evidence: setup.Evidence{Service: "checkout",
				Summaries: []ingest.Summary{{Outcome: ingest.OutcomePayloadRejected, Events: 2, Detail: "malformed OTLP payload", LastAt: at(1)}}},
			want: setup.StatePayloadRejected,
		},
		{
			name: "arriving under another name",
			evidence: setup.Evidence{Service: "checkout",
				Summaries: []ingest.Summary{{Service: "unknown_service:node", Outcome: ingest.OutcomeAccepted, Events: 9}}},
			want: setup.StateWrongService,
		},
		{
			// A key pasted in two attempts: the first was wrong, the second
			// works. Reporting the failure would send somebody to debug a
			// problem they have already fixed.
			name: "success outranks an earlier rejection",
			evidence: setup.Evidence{Service: "checkout", Spans: 4,
				Summaries: []ingest.Summary{
					{Outcome: ingest.OutcomeAuthRejected, Events: 3, LastAt: at(1)},
					{Service: "checkout", Outcome: ingest.OutcomeAccepted, Events: 2, LastAt: at(5)},
				}},
			want: setup.StateConnected,
		},
		{
			// Both kinds of refusal on one key: the credential is the one to
			// fix first, because a rejected request never reached the decoder.
			name: "the credential outranks the payload",
			evidence: setup.Evidence{Service: "checkout",
				Summaries: []ingest.Summary{
					{Outcome: ingest.OutcomePayloadRejected, Events: 1, LastAt: at(2)},
					{Outcome: ingest.OutcomeAuthRejected, Events: 1, LastAt: at(1)},
				}},
			want: setup.StateKeyRejected,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := setup.Diagnose(tc.evidence)
			if got.State != tc.want {
				t.Errorf("state = %q, want %q", got.State, tc.want)
			}
			if got.Headline == "" {
				t.Error("every state needs a headline; a panel with no sentence in it is the spinner this replaces")
			}
		})
	}
}

func TestDiagnoseNamesTheServiceItIsActuallySeeing(t *testing.T) {
	got := setup.Diagnose(setup.Evidence{Service: "checkout", Summaries: []ingest.Summary{
		{Service: "unknown_service:node", Outcome: ingest.OutcomeAccepted, Events: 9},
		{Service: "cart", Outcome: ingest.OutcomeAccepted, Events: 1},
	}})

	if len(got.OtherServices) != 2 || got.OtherServices[0] != "cart" {
		t.Errorf("other services = %v, want both, sorted", got.OtherServices)
	}
}

func TestDiagnoseCarriesTheCollectorsOwnReason(t *testing.T) {
	got := setup.Diagnose(setup.Evidence{Service: "checkout", Summaries: []ingest.Summary{
		{Outcome: ingest.OutcomeAuthRejected, Events: 1, Detail: "the key does not carry the ingest scope", LastAt: at(3)},
	}})

	if got.Detail != "the key does not carry the ingest scope" {
		t.Errorf("detail = %q, want the collector's own words: the category alone is not an answer", got.Detail)
	}
}
