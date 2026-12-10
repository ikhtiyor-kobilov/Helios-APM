package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/helios-io/helios/internal/api"
	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/model"
)

type memoryAgents struct {
	agents  map[string]model.Agent
	configs map[string]model.AgentRemoteConfig
}

func (m *memoryAgents) Agents(context.Context) ([]model.Agent, error) {
	out := []model.Agent{}
	for _, a := range m.agents {
		out = append(out, a)
	}
	return out, nil
}

func (m *memoryAgents) Agent(_ context.Context, uid string) (model.Agent, error) {
	a, ok := m.agents[uid]
	if !ok {
		return model.Agent{}, model.ErrNotFound
	}
	return a, nil
}

func (m *memoryAgents) SetRemoteConfig(_ context.Context, uid string, rc model.AgentRemoteConfig) error {
	if _, ok := m.agents[uid]; !ok {
		return model.ErrNotFound
	}
	m.configs[uid] = rc
	return nil
}

const supervisedConfig = "receivers:\n  docker_stats: {}\n  hostmetrics: {}\n"

func agentsHarness(t *testing.T) (*authHarness, *memoryAgents) {
	t.Helper()
	agents := &memoryAgents{
		agents: map[string]model.Agent{
			// Under a supervisor: reports_status | accepts_remote_config.
			"supervised": {InstanceUID: "supervised", CapabilitiesBitmap: 1 | 2, EffectiveConfig: supervisedConfig},
			"hostonly":   {InstanceUID: "hostonly", CapabilitiesBitmap: 1 | 2, EffectiveConfig: "receivers:\n  hostmetrics: {}\n"},
			// A collector's own opamp extension.
			"extension": {InstanceUID: "extension", CapabilitiesBitmap: 1 | 4, EffectiveConfig: supervisedConfig},
		},
		configs: map[string]model.AgentRemoteConfig{},
	}
	h := newAuthServerWith(t, authTestConfig(), func(o *api.Options) { o.Agents = agents })
	return h, agents
}

func TestAgentConfig_IsSetForASupervisedAgent(t *testing.T) {
	h, agents := agentsHarness(t)
	session, csrf := h.seed(t, "admin@example.com", auth.RoleAdmin)

	rec := request(t, h.handler, http.MethodPut, "/api/v1/agents/supervised/config",
		`{"container_interval":"30s","host_interval":"1m","log_level":"info"}`, withSession(session, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	rc, ok := agents.configs["supervised"]
	if !ok {
		t.Fatal("not kept")
	}
	if rc.Settings.ContainerInterval != "30s" || rc.UpdatedBy == "" || len(rc.Hash) != 64 ||
		!strings.Contains(rc.Body, "collection_interval: 1m") {
		t.Errorf("kept = %+v", rc)
	}
	var got model.Agent
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.RemoteConfig == nil || got.RemoteConfig.Hash != rc.Hash {
		t.Errorf("answer = %s (%v)", rec.Body, err)
	}
}

func TestAgentConfig_RefusesWhatCannotBeApplied(t *testing.T) {
	h, agents := agentsHarness(t)
	session, csrf := h.seed(t, "admin@example.com", auth.RoleAdmin)

	cases := []struct {
		uid, body string
		status    int
	}{
		{"supervised", `{"host_interval":"1s"}`, http.StatusBadRequest},
		{"supervised", `{"log_level":"trace"}`, http.StatusBadRequest},
		{"supervised", `{"exporters":"x"}`, http.StatusBadRequest},
		{"extension", `{"host_interval":"1m"}`, http.StatusConflict},
		{"hostonly", `{"container_interval":"15s"}`, http.StatusConflict},
		{"missing", `{"host_interval":"1m"}`, http.StatusNotFound},
	}
	for _, c := range cases {
		rec := request(t, h.handler, http.MethodPut, "/api/v1/agents/"+c.uid+"/config", c.body, withSession(session, csrf))
		if rec.Code != c.status {
			t.Errorf("%s %s: status = %d, want %d: %s", c.uid, c.body, rec.Code, c.status, rec.Body)
		}
	}
	if len(agents.configs) != 0 {
		t.Errorf("kept %v", agents.configs)
	}
}

func TestAgentConfig_NeedsSettingsWrite(t *testing.T) {
	h, agents := agentsHarness(t)
	session, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)
	rec := request(t, h.handler, http.MethodPut, "/api/v1/agents/supervised/config", `{"log_level":"info"}`, withSession(session, csrf))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
	if len(agents.configs) != 0 {
		t.Error("a viewer changed an agent")
	}
}
