//go:build integration

package postgres_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/alerting"
	"github.com/helios-io/helios/internal/incident"
	"github.com/helios-io/helios/internal/model"
	pgstore "github.com/helios-io/helios/internal/storage/postgres"
)

func TestAlerts_SummaryPhraseSurvivesTheRoundTrip(t *testing.T) {
	store := pgstore.NewAlertStore(connectClient(t))
	ctx := context.Background()
	suffix := time.Now().UnixNano()

	rule, err := store.SaveRule(ctx, alerting.Rule{
		Name: fmt.Sprintf("phrase-%d", suffix), Kind: alerting.KindThreshold,
		Severity: alerting.SeverityWarning, Definition: alerting.Definition{Threshold: 1},
	})
	if err != nil {
		t.Fatalf("SaveRule: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteRule(context.Background(), rule.ID) })

	now := time.Now().UTC().Truncate(time.Millisecond)
	state := alerting.State{
		Fingerprint: fmt.Sprintf("phrase-%d", suffix), RuleID: rule.ID, Service: "checkout",
		Phase: alerting.PhaseFiring, Value: 2, Summary: "error rate 2 above 1",
		Since: now, FiringSince: &now, LastEvaluatedAt: now,
		SummaryPhrase: model.Say("alert.threshold", "metric", "error_rate", "value", "2"),
	}
	if err := store.SaveAlertState(ctx, state, nil); err != nil {
		t.Fatalf("SaveAlertState: %v", err)
	}

	got, err := store.AlertState(ctx, state.Fingerprint)
	if err != nil {
		t.Fatalf("AlertState: %v", err)
	}
	if got.SummaryPhrase == nil || got.SummaryPhrase.Key != "alert.threshold" ||
		got.SummaryPhrase.Args["metric"] != "error_rate" || got.SummaryPhrase.Args["value"] != "2" {
		t.Errorf("phrase read back as %+v", got.SummaryPhrase)
	}

	// A breach without a catalogue form, an objective's burn, writes no phrase:
	// the row must read back as nil, not as an empty phrase the console would
	// try to say.
	state.SummaryPhrase = nil
	if err := store.SaveAlertState(ctx, state, nil); err != nil {
		t.Fatalf("SaveAlertState without a phrase: %v", err)
	}
	got, err = store.AlertState(ctx, state.Fingerprint)
	if err != nil {
		t.Fatalf("AlertState: %v", err)
	}
	if got.SummaryPhrase != nil {
		t.Errorf("no phrase read back as %+v, want nil", got.SummaryPhrase)
	}
}

func TestAlerts_RecoveryAndReminderSurviveTheRoundTrip(t *testing.T) {
	store := pgstore.NewAlertStore(connectClient(t))
	ctx := context.Background()
	suffix := time.Now().UnixNano()

	rule, err := store.SaveRule(ctx, alerting.Rule{
		Name: fmt.Sprintf("recovery-%d", suffix), Kind: alerting.KindThreshold,
		Severity: alerting.SeverityWarning, Definition: alerting.Definition{Threshold: 1},
		ResolveAfter: 5 * time.Minute, RepeatEvery: 4 * time.Hour,
	})
	if err != nil {
		t.Fatalf("SaveRule: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteRule(context.Background(), rule.ID) })
	if rule.ResolveAfter != 5*time.Minute || rule.RepeatEvery != 4*time.Hour {
		t.Fatalf("saved rule = %+v", rule)
	}

	now := time.Now().UTC().Truncate(time.Millisecond)
	state := alerting.State{
		Fingerprint: fmt.Sprintf("recovery-%d", suffix), RuleID: rule.ID, Service: "checkout",
		Phase: alerting.PhaseFiring, Since: now, FiringSince: &now, LastEvaluatedAt: now, ClearSince: &now,
	}
	if err := store.SaveAlertState(ctx, state, nil); err != nil {
		t.Fatalf("SaveAlertState: %v", err)
	}
	states, err := store.AlertStates(ctx)
	if err != nil {
		t.Fatalf("AlertStates: %v", err)
	}
	got := states[state.Fingerprint]
	if got.ClearSince == nil || !got.ClearSince.Equal(now) {
		t.Fatalf("clear_since = %v, want %v", got.ClearSince, now)
	}
}

func TestIncidents_AnIncidentIsOrphanedOnlyOnceItsRuleIsDeleted(t *testing.T) {
	client := connectClient(t)
	alerts, incidents := pgstore.NewAlertStore(client), pgstore.NewIncidentStore(client)
	ctx := context.Background()
	suffix := time.Now().UnixNano()

	rule, err := alerts.SaveRule(ctx, alerting.Rule{
		Name: fmt.Sprintf("orphan-%d", suffix), Kind: alerting.KindThreshold,
		Severity: alerting.SeverityWarning, Definition: alerting.Definition{Threshold: 1},
	})
	if err != nil {
		t.Fatalf("SaveRule: %v", err)
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	fingerprint := fmt.Sprintf("orphan-%d", suffix)
	if err := alerts.SaveAlertState(ctx, alerting.State{
		Fingerprint: fingerprint, RuleID: rule.ID, Phase: alerting.PhaseFiring,
		Since: now, FiringSince: &now, LastEvaluatedAt: now,
	}, nil); err != nil {
		t.Fatalf("SaveAlertState: %v", err)
	}
	one := incident.Incident{
		Title: "orphan", Status: incident.StatusOpen, Severity: incident.SeverityWarning,
		Fingerprint: fingerprint, AlertRuleID: rule.ID, StartedAt: now,
	}
	opened, err := incidents.CreateIncident(ctx, one, incident.DetectedEvent(one, "", now))
	if err != nil {
		t.Fatalf("CreateIncident: %v", err)
	}

	isOrphan := func() bool {
		orphans, err := incidents.OrphanedIncidents(ctx)
		if err != nil {
			t.Fatalf("OrphanedIncidents: %v", err)
		}
		for _, orphan := range orphans {
			if orphan.ID == opened.ID {
				return true
			}
		}
		return false
	}
	if isOrphan() {
		t.Fatal("an incident whose alert still exists is not an orphan")
	}
	if err := alerts.DeleteRule(ctx, rule.ID); err != nil {
		t.Fatalf("DeleteRule: %v", err)
	}
	if !isOrphan() {
		t.Fatal("the incident of a deleted rule was not found: nothing will ever close it")
	}
}
