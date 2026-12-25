package setup_test

import (
	"strings"
	"testing"
	"time"

	"github.com/sirius-io/sirius/internal/ingest"
	"github.com/sirius-io/sirius/internal/setup"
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

// The paste-an-existing-key path sends no key_prefix, so the counters the API
// reads are every key's. A rejection in them belongs to whichever key produced
// it, and before this was handled a service that had never sent a byte was
// told its own key was over quota.
func TestDiagnoseDoesNotBlameThisServiceForAnotherKeysRejection(t *testing.T) {
	evidence := setup.Evidence{Service: "checkout", AllKeys: true, Summaries: []ingest.Summary{
		{KeyPrefix: "srsk_abc", Outcome: ingest.OutcomeQuotaRejected, Events: 40, Detail: "the key is over its volume quota", LastAt: at(2)},
		{KeyPrefix: "srsk_abc", Outcome: ingest.OutcomeAuthRejected, Events: 3, LastAt: at(1)},
	}}

	got := setup.Diagnose(evidence)

	if got.State != setup.StateWaiting {
		t.Errorf("state = %q, want %q: nothing arrived for this service", got.State, setup.StateWaiting)
	}
	if len(got.OtherKeys) != 1 || got.OtherKeys[0] != "srsk_abc" {
		t.Errorf("other keys = %v, want the prefix the rejection belongs to", got.OtherKeys)
	}
	if got.Hint == "" || !strings.Contains(got.Hint, "srsk_abc") {
		t.Errorf("hint = %q, want it to name the key the rejection belongs to", got.Hint)
	}
}

// Unscoped counters can still be attributed when the row carries this service's
// name: a payload rejection names the service it was decoding for.
func TestDiagnoseStillBlamesARejectionThatNamesThisService(t *testing.T) {
	got := setup.Diagnose(setup.Evidence{Service: "checkout", AllKeys: true, Summaries: []ingest.Summary{
		{KeyPrefix: "srsk_zzz", Service: "checkout", Outcome: ingest.OutcomePayloadRejected, Events: 2, Detail: "malformed OTLP payload", LastAt: at(1)},
	}})

	if got.State != setup.StatePayloadRejected {
		t.Errorf("state = %q, want %q", got.State, setup.StatePayloadRejected)
	}
	if got.Detail != "malformed OTLP payload" {
		t.Errorf("detail = %q, want the collector's words", got.Detail)
	}
}

// A rejection on another key must not hide the fact that this service is
// working: the ordering of the checks stays what it was.
func TestDiagnoseIgnoresOtherKeysWhenSpansAreStored(t *testing.T) {
	got := setup.Diagnose(setup.Evidence{Service: "checkout", Spans: 5, AllKeys: true, Summaries: []ingest.Summary{
		{KeyPrefix: "srsk_abc", Outcome: ingest.OutcomeQuotaRejected, Events: 40, LastAt: at(2)},
	}})

	if got.State != setup.StateConnected {
		t.Errorf("state = %q, want %q", got.State, setup.StateConnected)
	}
	if len(got.OtherKeys) != 0 {
		t.Errorf("other keys = %v, want none reported once the service is connected", got.OtherKeys)
	}
}

// With a key named, the counters are that key's and every rejection in them is
// this key's: the behaviour that was there before must not change.
func TestDiagnoseKeepsBlamingTheKeyWhenTheCountersAreScopedToIt(t *testing.T) {
	got := setup.Diagnose(setup.Evidence{Service: "checkout", Summaries: []ingest.Summary{
		{KeyPrefix: "srsk_abc", Outcome: ingest.OutcomeQuotaRejected, Events: 40, Detail: "the key is over its volume quota", LastAt: at(2)},
	}})

	if got.State != setup.StateThrottled {
		t.Errorf("state = %q, want %q", got.State, setup.StateThrottled)
	}
	if len(got.OtherKeys) != 0 {
		t.Errorf("other keys = %v, want none: the rejection is this key's", got.OtherKeys)
	}
}
