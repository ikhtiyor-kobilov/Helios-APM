//go:build integration

package postgres_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/alerting"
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
