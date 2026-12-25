//go:build integration

package postgres_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/sirius-io/sirius/internal/alerting"
	pgstore "github.com/sirius-io/sirius/internal/storage/postgres"
	"github.com/sirius-io/sirius/internal/synthetic"
)

func TestSynthetic_ChecksResultsSummariesAndAvailability(t *testing.T) {
	client := connectClient(t)
	store := pgstore.NewSyntheticStore(client)
	ctx := context.Background()

	check, err := store.SaveCheck(ctx, synthetic.Check{
		Name: fmt.Sprintf("health-%d", time.Now().UnixNano()), URL: "https://shop.example/health",
		Method: "GET", IntervalSeconds: 60, TimeoutMS: 5000, Enabled: true,
	})
	if err != nil {
		t.Fatalf("SaveCheck: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteCheck(context.Background(), check.ID) })

	now := time.Now().UTC().Truncate(time.Second)
	certExpires := now.Add(20 * 24 * time.Hour)
	for i, ok := range []bool{true, false, true, true} {
		r := synthetic.Result{CheckID: check.ID, At: now.Add(time.Duration(i-4) * time.Minute), OK: ok, Status: 200, DurationMS: 10}
		if !ok {
			r.Status, r.Error = 503, "status 503"
		}
		// Read on an earlier run and not on the latest, as when that one timed
		// out before the handshake.
		if i == 2 {
			r.CertExpiresAt = &certExpires
		}
		if err := store.RecordResult(ctx, r); err != nil {
			t.Fatalf("RecordResult: %v", err)
		}
	}

	last, err := store.LastRuns(ctx)
	if err != nil || !last[check.ID].Equal(now.Add(-time.Minute)) {
		t.Errorf("LastRuns = %v, %v", last[check.ID], err)
	}
	summaries, err := store.Summaries(ctx, now.Add(-time.Hour))
	if err != nil {
		t.Fatalf("Summaries: %v", err)
	}
	sum := summaries[check.ID]
	if sum.Runs != 4 || sum.Failures != 1 || !sum.LastOK || sum.AvgMS != 10 {
		t.Errorf("summary = %+v", sum)
	}
	if sum.CertExpiresAt == nil || !sum.CertExpiresAt.Equal(certExpires) {
		t.Errorf("certificate expiry = %v, want %v from the run that read it", sum.CertExpiresAt, certExpires)
	}
	ok, total, err := store.Availability(ctx, check.ID, now.Add(-150*time.Second), now)
	if err != nil || ok != 2 || total != 2 {
		t.Errorf("Availability = %d/%d, %v; want the last two runs, both passing", ok, total, err)
	}
	if err := store.TrimResults(ctx, now.Add(-2*time.Minute)); err != nil {
		t.Fatalf("TrimResults: %v", err)
	}
	if results, _ := store.Results(ctx, check.ID, 10); len(results) != 2 {
		t.Errorf("after trimming, %d results, want the two at or after the cut", len(results))
	}
}

func TestAlertPolicies_RoundTripAndRuleKinds(t *testing.T) {
	client := connectClient(t)
	store := pgstore.NewAlertStore(client)
	ctx := context.Background()

	policy, err := store.SavePolicy(ctx, alerting.Policy{
		Name: fmt.Sprintf("critical-%d", time.Now().UnixNano()), Enabled: true,
		Severities: []alerting.Severity{"critical"}, Services: []string{"pay*"}, ChannelIDs: []int64{7},
	})
	if err != nil {
		t.Fatalf("SavePolicy: %v", err)
	}
	t.Cleanup(func() { _ = store.DeletePolicy(context.Background(), policy.ID) })

	enabled, err := store.EnabledPolicies(ctx)
	if err != nil {
		t.Fatalf("EnabledPolicies: %v", err)
	}
	var found bool
	for _, p := range enabled {
		if p.ID == policy.ID {
			found = p.Services[0] == "pay*" && p.ChannelIDs[0] == 7 && p.Severities[0] == "critical"
		}
	}
	if !found {
		t.Errorf("policy did not round-trip: %+v", enabled)
	}

	// The kind constraint has to know the two new kinds, or the rules cannot
	// be saved at all.
	for _, kind := range []alerting.Kind{alerting.KindLogMatch, alerting.KindSynthetic} {
		rule, err := store.SaveRule(ctx, alerting.Rule{
			Name: fmt.Sprintf("%s-%d", kind, time.Now().UnixNano()), Kind: kind, Service: "checkout",
			Severity: alerting.SeverityWarning, Enabled: true,
			Definition: alerting.Definition{Search: "boom", CheckID: 1, Threshold: 1},
		})
		if err != nil {
			t.Errorf("SaveRule(%s): %v", kind, err)
			continue
		}
		_ = store.DeleteRule(ctx, rule.ID)
	}
}
