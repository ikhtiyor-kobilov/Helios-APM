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

// Transaction detection: the rules that take a transaction out of the list.
//
// Reading them is services:read, the same as the registry, because a rule says
// something about how a service is watched and nothing about its telemetry.
// Writing is services:write. A rule names one service or every service; one
// for every service changes what everybody sees, so a caller scoped to some
// services may only write rules for those.

// TransactionRules is the persistence the detection endpoints need.
type TransactionRules interface {
	TransactionRules(ctx context.Context) ([]model.TransactionRule, error)
	CreateTransactionRule(ctx context.Context, rule model.TransactionRule) (model.TransactionRule, error)
	DeleteTransactionRule(ctx context.Context, id int64) error
}

func (s *Server) transactionRuleRoutes(mux *http.ServeMux) {
	if s.transactionRules == nil {
		return
	}
	s.route(mux, http.MethodGet, "/api/v1/transaction-rules", auth.PermServicesRead, s.handleTransactionRules)
	s.route(mux, http.MethodPost, "/api/v1/transaction-rules", auth.PermServicesWrite, s.handleCreateTransactionRule)
	s.route(mux, http.MethodDelete, "/api/v1/transaction-rules/{id}", auth.PermServicesWrite, s.handleDeleteTransactionRule)
}

// excludedTransactions is what a transaction list leaves out. A store that
// cannot answer fails the list rather than returning it unfiltered: a list
// that silently puts the health check back on top is a wrong answer that looks
// like a right one.
func (s *Server) excludedTransactions(ctx context.Context) ([]model.TransactionRule, error) {
	if s.transactionRules == nil {
		return nil, nil
	}
	return s.transactionRules.TransactionRules(ctx)
}

// visibleRule reports whether the caller may see a rule: every-service rules
// shape every list, so everyone sees them; a one-service rule is the service's.
func visibleRule(rule model.TransactionRule, allowed []string) bool {
	return allowed == nil || rule.Service == "" || slices.Contains(allowed, rule.Service)
}

func (s *Server) handleTransactionRules(w http.ResponseWriter, r *http.Request) error {
	rules, err := s.transactionRules.TransactionRules(r.Context())
	if err != nil {
		return err
	}
	allowed := principal(r).AllowedServices()
	visible := make([]model.TransactionRule, 0, len(rules))
	for _, rule := range rules {
		if visibleRule(rule, allowed) {
			visible = append(visible, rule)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"rules": visible})
	return nil
}

func (s *Server) handleCreateTransactionRule(w http.ResponseWriter, r *http.Request) error {
	var rule model.TransactionRule
	if err := decodeJSON(w, r, &rule); err != nil {
		return err
	}
	rule.Normalize()
	if err := s.mayWriteRule(r, rule); err != nil {
		return err
	}
	// The author is the session's, never the body's.
	rule.CreatedBy = nil
	if id := principal(r).UserID; id > 0 {
		rule.CreatedBy = &id
	}

	saved, err := s.transactionRules.CreateTransactionRule(r.Context(), rule)
	if errors.Is(err, model.ErrInvalid) {
		return badRequest("%s", err.Error())
	}
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, saved)
	return nil
}

func (s *Server) handleDeleteTransactionRule(w http.ResponseWriter, r *http.Request) error {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return badRequest("rule id must be a positive integer")
	}
	rules, err := s.transactionRules.TransactionRules(r.Context())
	if err != nil {
		return err
	}
	idx := slices.IndexFunc(rules, func(rule model.TransactionRule) bool { return rule.ID == id })
	// A rule the caller may not see answers the way a missing one does.
	if idx < 0 || !visibleRule(rules[idx], principal(r).AllowedServices()) {
		return notFound("no transaction rule with id %d", id)
	}
	if err := s.mayWriteRule(r, rules[idx]); err != nil {
		return err
	}
	if err := s.transactionRules.DeleteTransactionRule(r.Context(), id); err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return notFound("no transaction rule with id %d", id)
		}
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// mayWriteRule holds a scoped caller to their own services. A rule for every
// service would change the list for teams they are not on.
func (s *Server) mayWriteRule(r *http.Request, rule model.TransactionRule) error {
	return mayWriteServiceRule(r, rule.Service)
}

// mayWriteServiceRule is mayWriteRule for any rule that names one service or,
// empty, every service: transaction detection and error detection alike.
func mayWriteServiceRule(r *http.Request, service string) error {
	if principal(r).AllowedServices() == nil {
		return nil
	}
	if service == "" {
		return badRequest("a rule for every service changes what other teams see; name one of your services")
	}
	return requireServiceInScope(r, service)
}
