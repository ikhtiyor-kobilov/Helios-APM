package incident

import (
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

func TestPlanRecoveryComparesTheHourBeforeWithTheMinutesAfterTheFix(t *testing.T) {
	start := time.Date(2026, 12, 23, 10, 0, 20, 0, time.UTC)
	fixed := start.Add(40 * time.Minute) // 10:40:20
	one := Incident{Service: "checkout", Status: StatusResolved, StartedAt: start, ResolvedAt: &fixed}

	if plan, read := one.PlanRecovery(fixed.Add(2 * time.Minute)); read || plan.State != RecoveryWaiting ||
		plan.ReadyAt == nil || !plan.ReadyAt.Equal(time.Date(2026, 12, 23, 10, 46, 0, 0, time.UTC)) {
		t.Fatalf("two minutes after the fix: %+v read=%v, want waiting until 10:46", plan, read)
	}

	plan, read := one.PlanRecovery(fixed.Add(3 * time.Hour))
	if !read {
		t.Fatalf("hours later: %+v, want windows to read", plan)
	}
	clock := func(at time.Time) string { return at.Format("15:04:05") }
	if clock(plan.Before.From) != "08:50:00" || clock(plan.Before.To) != "09:50:00" {
		t.Errorf("before = %s..%s, want the hour that ends ten minutes before the start", clock(plan.Before.From), clock(plan.Before.To))
	}
	if clock(plan.After.From) != "10:41:00" || clock(plan.After.To) != "11:11:00" {
		t.Errorf("after = %s..%s, want half an hour from the minute after the fix", clock(plan.After.From), clock(plan.After.To))
	}

	if plan, _ := one.PlanRecovery(fixed.Add(12 * time.Minute)); clock(plan.After.To) != "10:52:00" {
		t.Errorf("after ends at %s, past the present", clock(plan.After.To))
	}
}

func TestPlanRecoveryHasNothingToSayAboutAnOpenOrUnattributedIncident(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	fixed := now.Add(-time.Hour)
	// Reopened: the mitigation stamp stays, and the incident is not fixed.
	reopened := Incident{Service: "checkout", Status: StatusOpen, MitigatedAt: &fixed}
	if plan, read := reopened.PlanRecovery(now); read || plan.State != RecoveryOpen {
		t.Errorf("reopened: %+v", plan)
	}
	if plan, read := (Incident{Status: StatusResolved, ResolvedAt: &fixed}).PlanRecovery(now); read || plan.State != RecoveryUnscoped {
		t.Errorf("no service: %+v", plan)
	}
}

func TestJudgeRecovery(t *testing.T) {
	side := func(calls, errors uint64, p95 time.Duration) model.Release {
		red := model.RED{Calls: calls, Errors: errors, ErrorRate: model.ErrorRatio(errors, calls), Latency: model.Quantiles{P95: uint64(p95)}}
		return model.Release{Operations: []model.ReleaseOperation{{Name: "POST /pay", RED: red}}}
	}
	healthy := side(1000, 1, 80*time.Millisecond)
	for name, tc := range map[string]struct {
		after model.Release
		want  RecoveryState
	}{
		"back to what it was":                      {side(500, 1, 85*time.Millisecond), RecoveryConfirmed},
		"no errors, and still three times as slow": {side(500, 0, 240*time.Millisecond), RecoveryFailed},
		"still failing":                            {side(500, 60, 80*time.Millisecond), RecoveryFailed},
		"nobody calls it any more":                 {model.Release{}, RecoveryUnknown},
	} {
		if got := (Recovery{}).Judge(healthy, tc.after); got.State != tc.want {
			t.Errorf("%s: %s, want %s", name, got.State, tc.want)
		}
	}
}
