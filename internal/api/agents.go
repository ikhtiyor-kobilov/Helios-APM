package api

import (
	"context"
	"net/http"

	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/opamp"
)

// Agents is what the OpAMP agents last reported, which the collector writes
// at /v1/opamp, and the remote configuration HELIOS sends them.
type Agents interface {
	Agents(ctx context.Context) ([]model.Agent, error)
	Agent(ctx context.Context, instanceUID string) (model.Agent, error)
	SetRemoteConfig(ctx context.Context, instanceUID string, rc model.AgentRemoteConfig) error
}

// The agents are an operator's view, like settings: an effective
// configuration names every endpoint and receiver a host runs, even with its
// secrets replaced.
func (s *Server) agentRoutes(mux *http.ServeMux) {
	if s.agents == nil {
		return
	}
	s.route(mux, http.MethodGet, "/api/v1/agents", auth.PermSettingsRead, s.handleAgents)
	s.route(mux, http.MethodGet, "/api/v1/agents/{uid}", auth.PermSettingsRead, s.handleAgent)
	s.route(mux, http.MethodPut, "/api/v1/agents/{uid}/config", auth.PermSettingsWrite, s.handleAgentConfig)
}

func (s *Server) handleAgents(w http.ResponseWriter, r *http.Request) error {
	agents, err := s.agents.Agents(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"agents": agents, "now": s.now().UTC()})
	return nil
}

func (s *Server) handleAgent(w http.ResponseWriter, r *http.Request) error {
	agent, err := s.agents.Agent(r.Context(), r.PathValue("uid"))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, agent)
	return nil
}

// handleAgentConfig sets the few values HELIOS can change on an agent. The
// agent is sent them on its next report (every 30 s); whether it applied them
// is its own word, shown on the agent as remote_config_status.
func (s *Server) handleAgentConfig(w http.ResponseWriter, r *http.Request) error {
	var settings model.AgentSettings
	if err := decodeJSON(w, r, &settings); err != nil {
		return err
	}
	if err := opamp.ValidateSettings(settings); err != nil {
		return badRequest("%s", err.Error())
	}
	uid := r.PathValue("uid")
	agent, err := s.agents.Agent(r.Context(), uid)
	if err != nil {
		return err
	}
	if !agent.AcceptsRemoteConfig() {
		return conflict("this agent does not accept configuration from HELIOS; run it under the OpAMP supervisor (deploy/agent)")
	}
	if err := opamp.SettingFits(settings, agent.EffectiveConfig); err != nil {
		return conflict("%s", err.Error())
	}
	body, hash := opamp.RenderSettings(settings)
	rc := model.AgentRemoteConfig{Settings: settings, Body: body, Hash: hash, UpdatedBy: principal(r).Label(), UpdatedAt: s.now().UTC()}
	if err := s.agents.SetRemoteConfig(r.Context(), uid, rc); err != nil {
		return err
	}
	agent.RemoteConfig = &rc
	writeJSON(w, http.StatusOK, agent)
	return nil
}
