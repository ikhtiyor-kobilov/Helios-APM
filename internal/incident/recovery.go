package incident

import (
	"time"

	"github.com/sirius-io/sirius/internal/model"
)

// Whether the fix worked.
//
// "Resolved" is somebody's word, or an alert that stopped firing. Neither says
// the service answers as it did before: an alert on errors closes while p95 is
// still three times what it was. So the hour before the incident is compared
// with the minutes after its fix, by the comparison a deploy is judged by.

// RecoveryState is the answer in one word.
type RecoveryState string

const (
	// RecoveryOpen is an incident nobody has called fixed.
	RecoveryOpen RecoveryState = "open"
	// RecoveryUnscoped is an incident that names no service, so there is
	// nothing to measure.
	RecoveryUnscoped RecoveryState = "unscoped"
	// RecoveryWaiting is a fix too recent to judge.
	RecoveryWaiting RecoveryState = "waiting"
	// RecoveryConfirmed is no operation worse than before the incident.
	RecoveryConfirmed RecoveryState = "recovered"
	// RecoveryFailed is at least one operation still worse than before it.
	RecoveryFailed RecoveryState = "not_recovered"
	// RecoveryUnknown is too few requests on one side to say. It is not good
	// news: a service nobody can reach has no failing requests either.
	RecoveryUnknown RecoveryState = "insufficient"
)

const (
	// recoveryLead is left out before the start: an alert opens the incident
	// only after the trouble has lasted a while, and those minutes are not
	// what healthy looked like.
	recoveryLead   = 10 * time.Minute
	recoveryBefore = time.Hour
	// recoverySettle is how long after the fix the first answer is given, and
	// recoveryAfter how much of the time after it is judged. Past that, what
	// is measured is the rest of the day.
	recoverySettle = 5 * time.Minute
	recoveryAfter  = 30 * time.Minute
	// maxRecoveryOperations bounds the answer; the comparison ranks the worst
	// first.
	maxRecoveryOperations = 10
)

// Recovery is whether an incident's service came back, and the measurements
// that say so.
type Recovery struct {
	State RecoveryState `json:"state"`
	// ReadyAt is when a waiting answer can be given.
	ReadyAt *time.Time `json:"ready_at,omitempty"`
	// Before and After are the two windows compared.
	Before *model.TimeRange `json:"before,omitempty"`
	After  *model.TimeRange `json:"after,omitempty"`
	// Operations are the service's operations, the ones still worse first.
	Operations []model.OperationComparison `json:"operations"`
}

// PlanRecovery says which windows to compare, or why there is nothing to
// compare yet: read is false when the state is already the whole answer.
func (i Incident) PlanRecovery(now time.Time) (plan Recovery, read bool) {
	plan = Recovery{Operations: []model.OperationComparison{}}
	fixed := i.ResolvedAt
	if i.Status == StatusMitigated {
		fixed = i.MitigatedAt
	}
	switch {
	case i.Status != StatusMitigated && i.Status != StatusResolved, fixed == nil:
		plan.State = RecoveryOpen
		return plan, false
	case i.Service == "":
		plan.State = RecoveryUnscoped
		return plan, false
	}
	// The rollups are per minute, and the minute of the fix holds both sides.
	from := fixed.UTC().Truncate(time.Minute).Add(time.Minute)
	if ready := from.Add(recoverySettle); now.Before(ready) {
		plan.State, plan.ReadyAt = RecoveryWaiting, &ready
		return plan, false
	}
	to := from.Add(recoveryAfter)
	if now.Before(to) {
		to = now.UTC().Truncate(time.Minute)
	}
	end := i.StartedAt.UTC().Add(-recoveryLead).Truncate(time.Minute)
	plan.Before = &model.TimeRange{From: end.Add(-recoveryBefore), To: end}
	plan.After = &model.TimeRange{From: from, To: to}
	return plan, true
}

// Judge fills in the answer from the two sides.
func (r Recovery) Judge(before, after model.Release) Recovery {
	comparison := model.CompareReleases(before, after)
	switch comparison.Verdict {
	case model.ReleaseRegressed:
		r.State = RecoveryFailed
	case model.ReleaseImproved, model.ReleaseUnchanged:
		r.State = RecoveryConfirmed
	default:
		r.State = RecoveryUnknown
	}
	r.Operations = comparison.Operations
	if len(r.Operations) > maxRecoveryOperations {
		r.Operations = r.Operations[:maxRecoveryOperations]
	}
	return r
}
