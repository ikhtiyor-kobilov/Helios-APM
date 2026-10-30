package alerting

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// The state machine. One row per fingerprint, and the only transition that
// notifies is the one into firing.
//
// The point of holding state at all is deduplication: a condition that is true
// for an hour is evaluated a hundred and twenty times and is one alert. An
// alerting system that notifies per evaluation is one people mute.

// Phase is where an alert is in its life.
type Phase string

const (
	// PhaseOK is the condition not holding.
	PhaseOK Phase = "ok"
	// PhasePending is the condition holding, but not yet for the rule's `for`
	// duration.
	PhasePending Phase = "pending"
	// PhaseFiring is the condition having held long enough. Somebody has been
	// told.
	PhaseFiring Phase = "firing"
	// PhaseResolved is a firing alert whose condition stopped holding. It is a
	// phase rather than a deletion because the resolution is itself worth
	// delivering, and because a list of what recently recovered is what an
	// operator reads after an incident.
	PhaseResolved Phase = "resolved"
)

// State is what is remembered between evaluations.
type State struct {
	Fingerprint string
	RuleID      int64
	Service     string
	Environment string
	Operation   string
	Phase       Phase
	Value       float64
	Summary     string
	// SummaryPhrase is Summary in catalogue form, nil where it has none.
	SummaryPhrase *model.Phrase

	// Since is when the current phase began: how long it has been pending, or
	// how long it has been firing.
	Since time.Time
	// FiringSince survives the transition into resolved, which Since does not,
	// so the recovery message can say how long the problem lasted. That number
	// is the first thing asked in a postmortem.
	FiringSince     *time.Time
	LastEvaluatedAt time.Time
	LastNotifiedAt  *time.Time
	AcknowledgedAt  *time.Time
	AcknowledgedBy  string
	EscalatedAt     *time.Time
}

// Notification is what the evaluator asks the delivery side to send.
type Notification string

const (
	NotifyNone       Notification = ""
	NotifyFiring     Notification = "firing"
	NotifyResolved   Notification = "resolved"
	NotifyEscalation Notification = "escalation"
)

// Decision is the outcome of one evaluation: the state to store and what, if
// anything, to deliver.
type Decision struct {
	State  State
	Notify Notification
}

// Fingerprint is an alert's identity.
//
// Rule, service, environment and operation — not the value, and not the time.
// Two evaluations of the same condition must produce the same fingerprint, or
// every evaluation is a new alert.
func Fingerprint(ruleID int64, service, environment, operation string) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d\x00%s\x00%s\x00%s", ruleID, service, environment, operation)))
	// Sixteen hex characters: enough that a collision is not a concern at any
	// plausible number of rules, short enough to appear in a URL and a
	// Telegram callback, which is limited to 64 bytes of data.
	return hex.EncodeToString(sum[:8])
}

// Step advances one alert.
//
// previous may be the zero State, which is how a series that has never been
// evaluated starts: phase "" behaves as ok.
func (r Rule) Step(previous State, breach Breach, now time.Time) Decision {
	next := previous
	next.RuleID = r.ID
	next.LastEvaluatedAt = now
	next.Value = breach.Value
	if breach.Summary != "" {
		next.Summary = breach.Summary
		next.SummaryPhrase = breach.Phrase
	}
	if next.Phase == "" {
		next.Phase = PhaseOK
	}

	if !breach.Firing {
		switch next.Phase {
		case PhaseFiring:
			next.Phase = PhaseResolved
			next.Since = now
			next.LastNotifiedAt = &now
			// Cleared on resolution: the next time this fires it is a new
			// problem, and an acknowledgement from the last one would silence
			// it before anybody saw it.
			next.AcknowledgedAt, next.AcknowledgedBy, next.EscalatedAt = nil, "", nil
			return Decision{State: next, Notify: NotifyResolved}
		case PhasePending:
			// Never announced, so nothing to announce the end of.
			next.Phase = PhaseOK
			next.Since = now
			next.FiringSince = nil
		case PhaseResolved:
			next.Phase = PhaseOK
			next.Since = now
			next.FiringSince = nil
		}
		return Decision{State: next}
	}

	switch next.Phase {
	case PhaseOK, PhaseResolved, "":
		next.Phase = PhasePending
		next.Since = now
		// A rule with no `for` fires on the first evaluation, which is what a
		// heartbeat wants: the delay is already in its staleness window.
		if r.pendingFor() <= 0 {
			return r.fire(next, now)
		}
		return Decision{State: next}

	case PhasePending:
		if now.Sub(next.Since) >= r.pendingFor() {
			return r.fire(next, now)
		}
		return Decision{State: next}

	case PhaseFiring:
		// Still firing. The only thing that can happen here is escalation, and
		// only for an alert nobody has acknowledged.
		if r.EscalateAfter > 0 && next.AcknowledgedAt == nil && next.EscalatedAt == nil &&
			now.Sub(next.Since) >= r.EscalateAfter {
			next.EscalatedAt = &now
			next.LastNotifiedAt = &now
			return Decision{State: next, Notify: NotifyEscalation}
		}
		return Decision{State: next}
	}
	return Decision{State: next}
}

// pendingFor is how long a breach must hold before it is announced.
//
// A burn rule's short window already is that delay — it is the half of the pair
// that says the burn is still happening — so applying `for` on top would delay
// every SLO alert twice, and a 14.4x burn is not something to sit on for five
// more minutes.
func (r Rule) pendingFor() time.Duration {
	if r.Kind == KindSLOBurn {
		return 0
	}
	return r.For
}

func (r Rule) fire(next State, now time.Time) Decision {
	next.Phase = PhaseFiring
	next.Since = now
	firingSince := now
	next.FiringSince = &firingSince
	next.LastNotifiedAt = &now
	return Decision{State: next, Notify: NotifyFiring}
}

// Acknowledge records that a human took it. It stops escalation and nothing
// else: an acknowledged alert is still firing, because acknowledging a problem
// does not fix it.
func (s State) Acknowledge(by string, at time.Time) State {
	if s.AcknowledgedAt != nil {
		return s
	}
	s.AcknowledgedAt = &at
	s.AcknowledgedBy = by
	return s
}

// Active reports whether this alert is one an operator should be looking at.
func (s State) Active() bool { return s.Phase == PhaseFiring }
