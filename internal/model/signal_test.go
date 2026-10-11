package model

import "testing"

func TestEventTypeValidAndFailure(t *testing.T) {
	if !EventTimeout.Valid() {
		t.Fatal("timeout should be a known event type")
	}
	if EventType("meltdown").Valid() {
		t.Fatal("an unknown type must not validate: a rules engine over an open vocabulary does nothing")
	}
	if !EventTimeout.IsFailure() || !EventPoolExhaustion.IsFailure() {
		t.Fatal("a timeout and a saturated pool are failures on their own")
	}
	if EventRequest.IsFailure() || EventDeployment.IsFailure() {
		t.Fatal("a request and a deploy are context, not failures")
	}
	if len(EventTypes()) != 13 {
		t.Fatalf("EventTypes() has %d entries, want the 13 the spec names", len(EventTypes()))
	}
}

func TestAnomalySeverityOrdering(t *testing.T) {
	if !SeverityCritical.AtLeast(SeverityHigh) || !SeverityHigh.AtLeast(SeverityHigh) {
		t.Fatal("severity ordering is wrong at the top")
	}
	if SeverityLow.AtLeast(SeverityMedium) {
		t.Fatal("low must not satisfy a medium threshold")
	}
}

// The identifier has to be a function of the content and nothing else: two
// investigations over the same window must agree, or a causal edge stored by
// one cannot be resolved by the other.
func TestDeriveIDIsDeterministicAndDistinguishing(t *testing.T) {
	base := SignalEvent{Type: EventError, Service: "payment", Endpoint: "/charge"}
	first, second := base.DeriveID(), base.DeriveID()
	if first.ID != second.ID {
		t.Fatal("DeriveID is not deterministic")
	}

	other := base
	other.Endpoint = "/refund"
	if base.DeriveID().ID == other.DeriveID().ID {
		t.Fatal("two endpoints collided onto one id")
	}

	// Same instant, same everything but the trace: still two events.
	a, b := base, base
	a.TraceID, b.TraceID = "aa", "bb"
	if a.DeriveID().ID == b.DeriveID().ID {
		t.Fatal("two traces collided onto one id")
	}
}

func TestSignalEventComponentAndSubject(t *testing.T) {
	call := SignalEvent{Service: "order", Dependency: "postgres"}
	if got := call.Component(); got != "postgres" {
		t.Fatalf("Component() = %q, want the dependency: a slow call is evidence about what was called", got)
	}
	if got := call.Subject(); got != "order → postgres" {
		t.Fatalf("Subject() = %q", got)
	}

	own := SignalEvent{Service: "order", Endpoint: "/checkout"}
	if got := own.Component(); got != "order" {
		t.Fatalf("Component() = %q, want the service", got)
	}
	if got := own.Subject(); got != "order /checkout" {
		t.Fatalf("Subject() = %q", got)
	}
}

func TestRelationshipCausal(t *testing.T) {
	if !RelCaused.Causal() || !RelPropagatedTo.Causal() {
		t.Fatal("caused and propagated_to assert causation")
	}
	// The one this layer exists to keep separate.
	if RelCorrelated.Causal() {
		t.Fatal("correlated_with must never count as causation")
	}
}

// A retry ratio is retries over first attempts. Both halves are counted, so
// the ratio is arithmetic rather than a guess, and a window with no client
// calls in it reports nothing rather than dividing by zero.
func TestSignalCountsRetryRatio(t *testing.T) {
	// 900 attempts for 300 logical calls is two retries per call.
	counts := SignalCounts{ClientCalls: 900, DistinctClientCalls: 300}
	if got := counts.RetryRatio(); got != 2 {
		t.Fatalf("retry ratio = %v, want 2", got)
	}
	// No repetition is no retries, not a missing measurement.
	clean := SignalCounts{ClientCalls: 300, DistinctClientCalls: 300}
	if got := clean.RetryRatio(); got != 0 {
		t.Fatalf("retry ratio = %v, want 0", got)
	}
	if got := (SignalCounts{}).RetryRatio(); got != 0 {
		t.Fatalf("retry ratio = %v with nothing measured, want 0", got)
	}
	// A sampled window can drop the repeats and keep the originals; a negative
	// ratio is not a meaningful answer.
	if got := (SignalCounts{ClientCalls: 100, DistinctClientCalls: 300}).RetryRatio(); got != 0 {
		t.Fatalf("retry ratio = %v, want it floored at 0", got)
	}
}
