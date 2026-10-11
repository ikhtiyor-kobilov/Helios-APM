package model

import (
	"fmt"
	"strings"
	"time"
)

// TransactionThresholds are the slow, very slow and stall thresholds an
// operator set for one business transaction.
//
// By default a transaction is graded against its own history: slow is three
// times its usual median, stalled ten times. That is right for most of them
// and wrong for the few with a promise attached — a checkout that must answer
// in 800ms is slow at 800ms whatever it did last week. a classic APM calls these
// static thresholds; they replace the multiples for that one transaction
// everywhere it is graded: the list, its page, the scorecard over time and the
// health rules that read the slow and stalled shares.
type TransactionThresholds struct {
	Service    string    `json:"service"`
	Name       string    `json:"name"`
	SlowMs     int       `json:"slow_ms"`
	VerySlowMs int       `json:"very_slow_ms"`
	StalledMs  int       `json:"stalled_ms"`
	UpdatedBy  *int64    `json:"updated_by,omitempty"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// maxThresholdMs is ten minutes: past that a request is not slow, it is a job.
const maxThresholdMs = 10 * 60 * 1000

// Normalize trims what a form leaves behind.
func (t *TransactionThresholds) Normalize() {
	t.Service = strings.TrimSpace(t.Service)
	t.Name = strings.TrimSpace(t.Name)
}

// Validate refuses thresholds that would grade nothing or everything.
func (t TransactionThresholds) Validate() error {
	switch {
	case t.Service == "" || t.Name == "":
		return fmt.Errorf("%w: thresholds belong to one transaction: service and name are required", ErrInvalid)
	case t.SlowMs <= 0:
		return fmt.Errorf("%w: slow_ms must be positive", ErrInvalid)
	case t.VerySlowMs <= t.SlowMs:
		return fmt.Errorf("%w: very_slow_ms must be above slow_ms", ErrInvalid)
	case t.StalledMs <= t.VerySlowMs:
		return fmt.Errorf("%w: stalled_ms must be above very_slow_ms", ErrInvalid)
	case t.StalledMs > maxThresholdMs:
		return fmt.Errorf("%w: stalled_ms is at most %d", ErrInvalid, maxThresholdMs)
	}
	return nil
}

// SlowNs, VerySlowNs and StalledNs are the thresholds in the unit the
// rollups count in.
func (t TransactionThresholds) SlowNs() uint64     { return uint64(t.SlowMs) * 1_000_000 }
func (t TransactionThresholds) VerySlowNs() uint64 { return uint64(t.VerySlowMs) * 1_000_000 }
func (t TransactionThresholds) StalledNs() uint64  { return uint64(t.StalledMs) * 1_000_000 }

// ThresholdsFor finds the thresholds set for one transaction, if any.
func ThresholdsFor(all []TransactionThresholds, service, name string) *TransactionThresholds {
	for i := range all {
		if all[i].Service == service && all[i].Name == name {
			return &all[i]
		}
	}
	return nil
}
