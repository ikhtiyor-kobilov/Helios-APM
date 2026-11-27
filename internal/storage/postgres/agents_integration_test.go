//go:build integration

package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/storage/postgres"
)

// An agent's report survives the round trip whole, the list leaves the
// configuration out, and a second report replaces the first.
func TestAgentStore_KeepsTheLatestReport(t *testing.T) {
	client := connectClient(t)
	store := postgres.NewAgentStore(client)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	uid := fmt.Sprintf("%032x", time.Now().UnixNano())
	t.Cleanup(func() {
		_, _ = client.Pool.Exec(context.Background(), "DELETE FROM agents WHERE instance_uid = $1", uid)
	})

	if _, err := store.Agent(ctx, uid); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("an unknown agent = %v, want ErrNotFound", err)
	}

	seen := time.Date(2026, 11, 27, 4, 0, 0, 0, time.UTC)
	healthy := false
	agent := model.Agent{
		InstanceUID: uid, KeyPrefix: "abcd1234",
		Identifying:        map[string]string{"service.name": "otelcol-contrib", "service.version": "0.120.0"},
		NonIdentifying:     map[string]string{"host.name": "node-02"},
		CapabilitiesBitmap: 1 | 4 | 2048,
		Healthy:            &healthy, HealthStatus: "StatusRecoverableError", LastError: "503",
		Components:      map[string]model.AgentComponent{"pipeline:metrics": {Healthy: false, Status: "StatusRecoverableError"}},
		EffectiveConfig: "exporters:\n  otlphttp: {}\n", ConfigReportedAt: &seen,
		SequenceNum: 3, FirstSeenAt: seen, LastSeenAt: seen,
	}
	if err := store.SaveAgent(ctx, agent); err != nil {
		t.Fatalf("SaveAgent: %v", err)
	}

	if n, err := store.CountAgents(ctx); err != nil || n < 1 {
		t.Fatalf("CountAgents = %d, %v; want the saved agent counted", n, err)
	}

	got, err := store.Agent(ctx, uid)
	if err != nil {
		t.Fatalf("Agent: %v", err)
	}
	if got.Identifying["service.version"] != "0.120.0" || got.NonIdentifying["host.name"] != "node-02" ||
		got.Healthy == nil || *got.Healthy || got.Components["pipeline:metrics"].Status != "StatusRecoverableError" ||
		got.EffectiveConfig != agent.EffectiveConfig || got.SequenceNum != 3 || len(got.Capabilities) != 3 {
		t.Fatalf("round trip = %+v", got)
	}

	later := seen.Add(time.Minute)
	agent.LastSeenAt, agent.SequenceNum, agent.Healthy = later, 4, nil
	if err := store.SaveAgent(ctx, agent); err != nil {
		t.Fatal(err)
	}
	list, err := store.Agents(ctx)
	if err != nil {
		t.Fatalf("Agents: %v", err)
	}
	for _, listed := range list {
		if listed.InstanceUID != uid {
			continue
		}
		if listed.EffectiveConfig != "" {
			t.Error("the list carried the configuration text")
		}
		if !listed.LastSeenAt.Equal(later) || listed.Healthy != nil || !listed.FirstSeenAt.Equal(seen) {
			t.Errorf("after the second report = %+v", listed)
		}
		return
	}
	t.Fatal("the agent is not in the list")
}
