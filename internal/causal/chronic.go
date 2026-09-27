package causal

import (
	"time"

	"github.com/helios-io/helios/internal/model"
)

// Chronic failures. Every real system fails a little all the time — cards
// declined over a limit, a client that sends a bad id — and an investigation
// window with a lead-in reads those as failures like any other. The earliest
// of them then wins "first bad event" and the ranking follows it, so an
// incident that began at 08:24 is blamed on a decline that has happened every
// minute since breakfast.
//
// A failure is chronic when it was already happening before the incident
// started, at the rate it has happened since. It stays on the timeline — it
// did happen — and leaves the reasoning about what started the incident.

const (
	// chronicMinBefore is how many times a fingerprint has to have occurred
	// before the start to be called a habit rather than a coincidence.
	chronicMinBefore = 3

	// chronicMinHistory is how much of the window has to lie before the start.
	// Seconds of history make any rate look like anything.
	chronicMinHistory = 2 * time.Minute

	// chronicRiseFactor is how much faster a fingerprint has to occur since
	// the start to be part of the incident. Twice, as with the detectors'
	// latency rules: less is within what a steady rate does minute to minute.
	chronicRiseFactor = 2.0
)

// ChronicFingerprints returns the fingerprints in events that did not move at
// start: seen before it at least chronicMinBefore times, and since it at less
// than chronicRiseFactor times the rate. Events without a fingerprint are never
// chronic.
func ChronicFingerprints(events []model.SignalEvent, window model.TimeRange, start time.Time) map[string]bool {
	before := start.Sub(window.From)
	after := window.To.Sub(start)
	if before < chronicMinHistory || after <= 0 {
		return nil
	}

	type counts struct{ before, after int }
	seen := map[string]*counts{}
	for _, e := range events {
		if e.Fingerprint == "" || e.Timestamp.Before(window.From) || !e.Timestamp.Before(window.To) {
			continue
		}
		c := seen[e.Fingerprint]
		if c == nil {
			c = &counts{}
			seen[e.Fingerprint] = c
		}
		if e.Timestamp.Before(start) {
			c.before++
		} else {
			c.after++
		}
	}

	out := map[string]bool{}
	for fp, c := range seen {
		if c.before < chronicMinBefore {
			continue
		}
		rateBefore := float64(c.before) / before.Seconds()
		rateAfter := float64(c.after) / after.Seconds()
		if rateAfter < chronicRiseFactor*rateBefore {
			out[fp] = true
		}
	}
	return out
}
