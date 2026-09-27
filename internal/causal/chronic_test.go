package causal

import (
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

func failuresOf(fingerprint string, from time.Time, every time.Duration, n int) []model.SignalEvent {
	out := make([]model.SignalEvent, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, model.SignalEvent{
			Timestamp: from.Add(time.Duration(i) * every), Type: model.EventError,
			Service: "checkout", Fingerprint: fingerprint, Status: model.StatusError.String(),
		})
	}
	return out
}

// A failure that was happening before the incident started, at the rate it
// happens since, is the background the incident happened against — not its
// first event. A shop that declines cards over a limit declines them all day.
func TestChronicFingerprintsAreTheOnesThatDidNotMoveAtTheStart(t *testing.T) {
	start := time.Date(2026, 9, 27, 8, 24, 0, 0, time.UTC)
	window := model.TimeRange{From: start.Add(-10 * time.Minute), To: start.Add(10 * time.Minute)}

	var events []model.SignalEvent
	// Declines: one a minute before and after.
	events = append(events, failuresOf("declined", window.From, time.Minute, 20)...)
	// New with the incident.
	events = append(events, failuresOf("timeout", start, 30*time.Second, 20)...)
	// There before, ten times as often since.
	events = append(events, failuresOf("pool", window.From, 3*time.Minute, 4)...)
	events = append(events, failuresOf("pool", start, 18*time.Second, 30)...)
	// Twice before: too few to call it a habit.
	events = append(events, failuresOf("rare", window.From, 4*time.Minute, 2)...)
	events = append(events, failuresOf("rare", start, 5*time.Minute, 2)...)

	chronic := ChronicFingerprints(events, window, start)
	want := map[string]bool{"declined": true}
	for fp := range want {
		if !chronic[fp] {
			t.Errorf("%s is not chronic, want it chronic", fp)
		}
	}
	for _, fp := range []string{"timeout", "pool", "rare"} {
		if chronic[fp] {
			t.Errorf("%s is chronic, want it part of the incident", fp)
		}
	}
}

// Without a stretch before the start there is nothing to call a habit.
func TestChronicFingerprintsNeedTimeBeforeTheStart(t *testing.T) {
	start := time.Date(2026, 9, 27, 8, 24, 0, 0, time.UTC)
	window := model.TimeRange{From: start.Add(-20 * time.Second), To: start.Add(10 * time.Minute)}
	events := failuresOf("declined", window.From, 2*time.Second, 300)

	if chronic := ChronicFingerprints(events, window, start); len(chronic) != 0 {
		t.Fatalf("chronic = %v, want none from twenty seconds of history", chronic)
	}
}
