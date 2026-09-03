package alerting

import (
	"context"
	"time"
)

// Store is the control-plane state the evaluator reads and writes.
//
// It is declared here rather than in the storage package, the way every other
// package in this codebase declares the store it needs: the loop is tested
// against a fake, and PostgreSQL satisfies this without knowing it exists.
type Store interface {
	// EnabledRules returns the rules to evaluate. Disabled ones are filtered
	// in the query, so a paused rule costs nothing per tick.
	EnabledRules(ctx context.Context) ([]Rule, error)
	// AlertStates returns the current state of every fingerprint, keyed by it.
	// The whole map rather than a lookup per rule: there is one row per active
	// series, which is the scale of the rules, not of the telemetry.
	AlertStates(ctx context.Context) (map[string]State, error)
	SaveAlertState(ctx context.Context, s State, rcaSnapshot []byte) error
	ActiveSilences(ctx context.Context, at time.Time) ([]Silence, error)
	// OnCallAt names whoever is on a shift covering this moment, so the
	// message can say who it is for.
	OnCallAt(ctx context.Context, at time.Time) ([]string, error)
}
