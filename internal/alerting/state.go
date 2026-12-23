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
	// ClearSince is when a firing alert's condition stopped holding, while the
	// rule's ResolveAfter has not yet passed. Nil when it is not recovering.
	ClearSince *time.Time
}

// Notification is what the evaluator asks the delivery side to send.
type Notification string

const (
	NotifyNone       Notification = ""
	NotifyFiring     Notification = "firing"
	NotifyResolved   Notification = "resolved"
	NotifyEscalation Notification = "escalation"
	// NotifyReminder repeats a firing alert nobody acknowledged, to the same
	// channels that heard it fire.
	NotifyReminder Notification = "reminder"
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
			// A flapping series is good for a minute between two bad ones.
			// Announcing that minute as a recovery is two messages and a new
			// incident per flap, so the recovery has to hold first.
			if r.ResolveAfter > 0 {
				if next.ClearSince == nil {
					clear := now
					next.ClearSince = &clear
				}
				if now.Sub(*next.ClearSince) < r.ResolveAfter {
					return Decision{State: next}
				}
			}
			next.ClearSince = nil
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
			// Ended, but nothing has shown it healthy yet: it waits here, so
			// the first measurement that does can close the incident.
			if breach.Unmeasured {
				return Decision{State: next}
			}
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
		// Still firing: a recovery in progress did not hold.
		next.ClearSince = nil
		// What can happen here is escalation or a reminder, and only for an
		// alert nobody has acknowledged. Escalation first: it is a one-off to
		// somebody else, and a reminder must not use up its moment.
		if next.AcknowledgedAt != nil {
			return Decision{State: next}
		}
		if r.EscalateAfter > 0 && next.EscalatedAt == nil && now.Sub(next.Since) >= r.EscalateAfter {
			next.EscalatedAt = &now
			next.LastNotifiedAt = &now
			return Decision{State: next, Notify: NotifyEscalation}
		}
		if r.RepeatEvery > 0 && next.LastNotifiedAt != nil && now.Sub(*next.LastNotifiedAt) >= r.RepeatEvery {
			next.LastNotifiedAt = &now
			return Decision{State: next, Notify: NotifyReminder}
		}
		return Decision{State: next}
	}
	return Decision{State: next}
}

// pendingFor is how long a breach must hold before it is announced.
func (r Rule) pendingFor() time.Duration {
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
