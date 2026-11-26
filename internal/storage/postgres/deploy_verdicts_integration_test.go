//go:build integration

package postgres_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
	pgstore "github.com/helios-io/helios/internal/storage/postgres"
)

func TestDeployVerdicts_PendingUntilJudgedThenOnTheTimeline(t *testing.T) {
	client := connectClient(t)
	store := pgstore.NewChangeStore(client)
	ctx := context.Background()
	service := fmt.Sprintf("verdict-%d", time.Now().UnixNano())
	at := time.Now().UTC().Add(-20 * time.Minute).Truncate(time.Second)

	deploy, err := store.Insert(ctx, model.ChangeEvent{Kind: model.ChangeDeploy, Service: service, Version: "v2", OccurredAt: at})
	if err != nil {
		t.Fatalf("Insert: %v", err)
	}
	// A config change is never judged: it carries no build to compare.
	if _, err := store.Insert(ctx, model.ChangeEvent{Kind: model.ChangeConfig, Service: service, OccurredAt: at}); err != nil {
		t.Fatalf("Insert config: %v", err)
	}
	t.Cleanup(func() {
		_, _ = client.Pool.Exec(context.Background(), "DELETE FROM change_events WHERE service_name = $1", service)
	})

	pending, err := store.PendingDeploys(ctx, at.Add(-time.Minute), at.Add(time.Minute), 100)
	if err != nil {
		t.Fatalf("PendingDeploys: %v", err)
	}
	if !containsChange(pending, deploy.ID) || len(onlyService(pending, service)) != 1 {
		t.Fatalf("pending = %+v, want the one deploy", onlyService(pending, service))
	}

	verdict := model.DeployVerdict{ChangeID: deploy.ID, Service: service, Verdict: model.ReleaseRegressed,
		Method: model.DeployByTime, Base: model.DeployBefore, Target: model.DeployAfter,
		Operations: []model.OperationComparison{{Name: "POST /pay", Verdict: model.ReleaseRegressed, Reasons: []string{"p95 900ms, was 200ms"}}},
		JudgedAt:   time.Now().UTC()}
	if err := store.SaveDeployVerdict(ctx, verdict); err != nil {
		t.Fatalf("SaveDeployVerdict: %v", err)
	}
	// The second write loses quietly: the first verdict stands.
	again := verdict
	again.Verdict = model.ReleaseImproved
	if err := store.SaveDeployVerdict(ctx, again); err != nil {
		t.Fatalf("SaveDeployVerdict again: %v", err)
	}

	pending, _ = store.PendingDeploys(ctx, at.Add(-time.Minute), at.Add(time.Minute), 100)
	if containsChange(pending, deploy.ID) {
		t.Fatal("a judged deploy is still pending")
	}

	timeline, err := store.Changes(ctx, model.ChangeFilter{Range: model.TimeRange{From: at.Add(-time.Minute), To: at.Add(time.Minute)}, Services: []string{service}})
	if err != nil {
		t.Fatalf("Changes: %v", err)
	}
	var judged, unjudged int
	for _, c := range timeline {
		switch {
		case c.Verdict == nil:
			unjudged++
		case c.Verdict.Verdict == model.ReleaseRegressed && c.Verdict.Operations[0].Name == "POST /pay":
			judged++
		default:
			t.Errorf("verdict = %+v", c.Verdict)
		}
	}
	if judged != 1 || unjudged != 1 {
		t.Fatalf("timeline = %d judged, %d unjudged; want 1 and 1", judged, unjudged)
	}
}

func containsChange(events []model.ChangeEvent, id int64) bool {
	for _, e := range events {
		if e.ID == id {
			return true
		}
	}
	return false
}

func onlyService(events []model.ChangeEvent, service string) []model.ChangeEvent {
	var out []model.ChangeEvent
	for _, e := range events {
		if e.Service == service {
			out = append(out, e)
		}
	}
	return out
}

// The version watcher reads the last two hours every tick: a build already in
// the log, posted by a pipeline or written on an earlier tick, is found
// within its hour and only there.
func TestChanges_HasDeployFindsTheSameBuildNearby(t *testing.T) {
	client := connectClient(t)
	store := pgstore.NewChangeStore(client)
	ctx := context.Background()
	service := fmt.Sprintf("hasdeploy-%d", time.Now().UnixNano())
	at := time.Now().UTC().Add(-30 * time.Minute).Truncate(time.Second)

	if _, err := store.Insert(ctx, model.ChangeEvent{Kind: model.ChangeDeploy, Service: service, Environment: "staging",
		Version: "v2", Source: model.ChangeSourceTelemetry, OccurredAt: at}); err != nil {
		t.Fatalf("Insert: %v", err)
	}
	t.Cleanup(func() {
		_, _ = client.Pool.Exec(context.Background(), "DELETE FROM change_events WHERE service_name = $1", service)
	})

	for _, c := range []struct {
		env, version string
		from, to     time.Time
		want         bool
	}{
		{"staging", "v2", at.Add(-time.Hour), at.Add(time.Hour), true},
		{"production", "v2", at.Add(-time.Hour), at.Add(time.Hour), false},
		{"staging", "v3", at.Add(-time.Hour), at.Add(time.Hour), false},
		{"staging", "v2", at.Add(time.Minute), at.Add(time.Hour), false},
	} {
		got, err := store.HasDeploy(ctx, service, c.env, c.version, c.from, c.to)
		if err != nil {
			t.Fatalf("HasDeploy: %v", err)
		}
		if got != c.want {
			t.Errorf("HasDeploy(%s, %s, %s..%s) = %v, want %v", c.env, c.version, c.from, c.to, got, c.want)
		}
	}
}
