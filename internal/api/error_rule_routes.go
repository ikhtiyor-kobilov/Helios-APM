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

// Error detection: the rules that say a failure is not an error.
//
// The permissions are transaction detection's, for the same reasons: a rule
// says how a service is judged and nothing about its telemetry, so reading is
// services:read and writing services:write. A rule for every service changes
// every team's error rate, so a caller scoped to some services may only write
// rules for those. The rules take effect in the collector, which reads them
// on a timer (ingest.ErrorRuleFilter); this API only keeps them.

// ErrorRules is the persistence the error detection endpoints need.
type ErrorRules interface {
	ErrorRules(ctx context.Context) ([]model.ErrorRule, error)
	CreateErrorRule(ctx context.Context, rule model.ErrorRule) (model.ErrorRule, error)
	DeleteErrorRule(ctx context.Context, id int64) error
}

func (s *Server) errorRuleRoutes(mux *http.ServeMux) {
	if s.errorRules == nil {
		return
	}
	s.route(mux, http.MethodGet, "/api/v1/error-rules", auth.PermServicesRead, s.handleErrorRules)
	s.route(mux, http.MethodPost, "/api/v1/error-rules", auth.PermServicesWrite, s.handleCreateErrorRule)
	s.route(mux, http.MethodDelete, "/api/v1/error-rules/{id}", auth.PermServicesWrite, s.handleDeleteErrorRule)
}

func visibleErrorRule(rule model.ErrorRule, allowed []string) bool {
	return allowed == nil || rule.Service == "" || slices.Contains(allowed, rule.Service)
}

func (s *Server) handleErrorRules(w http.ResponseWriter, r *http.Request) error {
	rules, err := s.errorRules.ErrorRules(r.Context())
	if err != nil {
		return err
	}
	allowed := principal(r).AllowedServices()
	visible := make([]model.ErrorRule, 0, len(rules))
	for _, rule := range rules {
		if visibleErrorRule(rule, allowed) {
			visible = append(visible, rule)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"rules": visible})
	return nil
}

func (s *Server) handleCreateErrorRule(w http.ResponseWriter, r *http.Request) error {
	var rule model.ErrorRule
	if err := decodeJSON(w, r, &rule); err != nil {
		return err
	}
	rule.Normalize()
	if err := mayWriteServiceRule(r, rule.Service); err != nil {
		return err
	}
	// The author is the session's, never the body's.
	rule.CreatedBy = nil
	if id := principal(r).UserID; id > 0 {
		rule.CreatedBy = &id
	}

	saved, err := s.errorRules.CreateErrorRule(r.Context(), rule)
	if errors.Is(err, model.ErrInvalid) {
		return badRequest("%s", err.Error())
	}
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, saved)
	return nil
}

func (s *Server) handleDeleteErrorRule(w http.ResponseWriter, r *http.Request) error {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return badRequest("rule id must be a positive integer")
	}
	rules, err := s.errorRules.ErrorRules(r.Context())
	if err != nil {
		return err
	}
	idx := slices.IndexFunc(rules, func(rule model.ErrorRule) bool { return rule.ID == id })
	// A rule the caller may not see answers the way a missing one does.
	if idx < 0 || !visibleErrorRule(rules[idx], principal(r).AllowedServices()) {
		return notFound("no error rule with id %d", id)
	}
	if err := mayWriteServiceRule(r, rules[idx].Service); err != nil {
		return err
	}
	if err := s.errorRules.DeleteErrorRule(r.Context(), id); err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return notFound("no error rule with id %d", id)
		}
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
