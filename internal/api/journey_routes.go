package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"

	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/model"
)

// Business journeys: transactions in order, read as a funnel.
//
// A journey crosses services, so it is visible only to a caller who may see
// every service it names — a funnel step is a count of another team's
// customers. Defining one is services:write; reading its funnel is
// telemetry:read, like any other window over spans.

// Journeys is the persistence the journey endpoints need.
type Journeys interface {
	Journeys(ctx context.Context) ([]model.Journey, error)
	Journey(ctx context.Context, id int64) (model.Journey, error)
	CreateJourney(ctx context.Context, journey model.Journey) (model.Journey, error)
	DeleteJourney(ctx context.Context, id int64) error
}

// JourneyFunnels reads a journey's funnel from the spans.
type JourneyFunnels interface {
	JourneyFunnel(ctx context.Context, journey model.Journey, f model.JourneyFilter) (model.Funnel, error)
}

func (s *Server) journeyRoutes(mux *http.ServeMux) {
	if s.journeys == nil || s.journeyFunnels == nil {
		return
	}
	s.route(mux, http.MethodGet, "/api/v1/journeys", auth.PermTelemetryRead, s.handleJourneys)
	s.route(mux, http.MethodPost, "/api/v1/journeys", auth.PermServicesWrite, s.handleCreateJourney)
	s.route(mux, http.MethodDelete, "/api/v1/journeys/{id}", auth.PermServicesWrite, s.handleDeleteJourney)
	s.route(mux, http.MethodGet, "/api/v1/journeys/{id}/funnel", auth.PermTelemetryRead, s.handleJourneyFunnel)
}

func visibleJourney(j model.Journey, allowed []string) bool {
	if allowed == nil {
		return true
	}
	for _, service := range j.Services() {
		if !slices.Contains(allowed, service) {
			return false
		}
	}
	return true
}

func (s *Server) handleJourneys(w http.ResponseWriter, r *http.Request) error {
	journeys, err := s.journeys.Journeys(r.Context())
	if err != nil {
		return err
	}
	allowed := principal(r).AllowedServices()
	journeys = slices.DeleteFunc(journeys, func(j model.Journey) bool { return !visibleJourney(j, allowed) })
	writeJSON(w, http.StatusOK, map[string]any{"journeys": journeys})
	return nil
}

func (s *Server) handleCreateJourney(w http.ResponseWriter, r *http.Request) error {
	var journey model.Journey
	if err := decodeJSON(w, r, &journey); err != nil {
		return err
	}
	journey.Normalize()
	if err := journey.Validate(); err != nil {
		return badRequest("%s", err.Error())
	}
	for _, service := range journey.Services() {
		if err := requireServiceInScope(r, service); err != nil {
			return err
		}
	}
	journey.ID = 0
	journey.CreatedBy = nil
	if id := principal(r).UserID; id > 0 {
		journey.CreatedBy = &id
	}
	saved, err := s.journeys.CreateJourney(r.Context(), journey)
	if errors.Is(err, model.ErrInvalid) {
		return badRequest("%s", err.Error())
	}
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, saved)
	return nil
}

// journeyFor is the journey a path names, answered as missing when the
// caller may not see every service in it.
func (s *Server) journeyFor(r *http.Request) (model.Journey, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return model.Journey{}, badRequest("journey id must be a positive integer")
	}
	journey, err := s.journeys.Journey(r.Context(), id)
	if errors.Is(err, model.ErrNotFound) || (err == nil && !visibleJourney(journey, principal(r).AllowedServices())) {
		return model.Journey{}, notFound("no journey with id %d", id)
	}
	return journey, err
}

func (s *Server) handleDeleteJourney(w http.ResponseWriter, r *http.Request) error {
	journey, err := s.journeyFor(r)
	if err != nil {
		return err
	}
	if err := s.journeys.DeleteJourney(r.Context(), journey.ID); err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return notFound("no journey with id %d", journey.ID)
		}
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) handleJourneyFunnel(w http.ResponseWriter, r *http.Request) error {
	journey, err := s.journeyFor(r)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	window, err := parseTimeRange(q, s.now())
	if err != nil {
		return err
	}
	users := s.businessUserAttrs
	if len(users) == 0 {
		users = model.DefaultUserAttributes
	}
	funnel, err := s.journeyFunnels.JourneyFunnel(r.Context(), journey, model.JourneyFilter{
		Range: window, Environment: q.Get("env"), UserAttributes: users,
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, funnel)
	return nil
}
