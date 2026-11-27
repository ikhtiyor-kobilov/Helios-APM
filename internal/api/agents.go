package api

import (
	"context"
	"net/http"

	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/model"
)

// Agents is what the OpAMP agents last reported. The collector writes it at
// /v1/opamp; these endpoints only read.
type Agents interface {
	Agents(ctx context.Context) ([]model.Agent, error)
	Agent(ctx context.Context, instanceUID string) (model.Agent, error)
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
