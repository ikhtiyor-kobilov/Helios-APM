package postgres

import (
	"testing"

	"github.com/helios-io/helios/internal/alerting"
	"github.com/helios-io/helios/internal/slo"
)

// A row written through the API carries no origin at all — the payload has no
// field for one — and manual is what an absent origin means. Anything else
// would let a caller invent a value the CHECK constraint then refuses, turning
// a missing field into a 500.
func TestOriginOrManual(t *testing.T) {
	// Both domain packages spell the values the same way, which is what lets
	// one helper normalise an objective's origin and a rule's.
	if string(alerting.OriginAutomatic) != string(slo.OriginAutomatic) {
		t.Fatal("the two packages disagree on what automatic is called")
	}
	cases := map[string]string{
		"":                          string(slo.OriginManual),
		string(slo.OriginManual):    string(slo.OriginManual),
		string(slo.OriginAutomatic): string(slo.OriginAutomatic),
		"something-else":            string(slo.OriginManual),
	}
	for given, want := range cases {
		if got := originOrManual(given); got != want {
			t.Errorf("originOrManual(%q) = %q, want %q", given, got, want)
		}
	}
}
