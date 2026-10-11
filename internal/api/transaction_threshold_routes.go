package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/model"
)

// Static transaction thresholds: slow, very slow and stall for one business
// transaction, set by an operator instead of derived from its baseline.
//
// The permissions are the detection rules': reading them is services:read,
// writing services:write, and a scoped caller is held to their own services.

// TransactionThresholdStore is the persistence the threshold endpoints need.
type TransactionThresholdStore interface {
	TransactionThresholds(ctx context.Context) ([]model.TransactionThresholds, error)
	SetTransactionThresholds(ctx context.Context, t model.TransactionThresholds) (model.TransactionThresholds, error)
	DeleteTransactionThresholds(ctx context.Context, service, name string) error
}

func (s *Server) transactionThresholdRoutes(mux *http.ServeMux) {
	if s.transactionThresholds == nil {
		return
	}
	s.route(mux, http.MethodGet, "/api/v1/transaction-thresholds", auth.PermServicesRead, s.handleTransactionThresholds)
	s.route(mux, http.MethodPut, "/api/v1/transaction-thresholds", auth.PermServicesWrite, s.handleSetTransactionThresholds)
	s.route(mux, http.MethodDelete, "/api/v1/transaction-thresholds", auth.PermServicesWrite, s.handleDeleteTransactionThresholds)
}

// staticThresholds is what a grading read applies. Like the exclusions, a
// store that cannot answer fails the read rather than grading against the
// baseline unannounced: a checkout graded "normal" by the wrong yardstick is
// a wrong answer that looks like a right one.
func (s *Server) staticThresholds(ctx context.Context) ([]model.TransactionThresholds, error) {
	if s.transactionThresholds == nil {
		return nil, nil
	}
	return s.transactionThresholds.TransactionThresholds(ctx)
}

func (s *Server) handleTransactionThresholds(w http.ResponseWriter, r *http.Request) error {
	all, err := s.transactionThresholds.TransactionThresholds(r.Context())
	if err != nil {
		return err
	}
	allowed := principal(r).AllowedServices()
	visible := make([]model.TransactionThresholds, 0, len(all))
	for _, t := range all {
		if serviceVisible(allowed, t.Service) {
			visible = append(visible, t)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"thresholds": visible})
	return nil
}

func (s *Server) handleSetTransactionThresholds(w http.ResponseWriter, r *http.Request) error {
	var t model.TransactionThresholds
	if err := decodeJSON(w, r, &t); err != nil {
		return err
	}
	t.Normalize()
	if t.Service != "" {
		if err := requireServiceInScope(r, t.Service); err != nil {
			return err
		}
	}
	// The author is the session's, never the body's.
	t.UpdatedBy = nil
	if id := principal(r).UserID; id > 0 {
		t.UpdatedBy = &id
	}
	saved, err := s.transactionThresholds.SetTransactionThresholds(r.Context(), t)
	if errors.Is(err, model.ErrInvalid) {
		return badRequest("%s", err.Error())
	}
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, saved)
	return nil
}

func (s *Server) handleDeleteTransactionThresholds(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	service, name := q.Get("service"), q.Get("name")
	if service == "" || name == "" {
		return badRequest("service and name are required")
	}
	if err := requireServiceInScope(r, service); err != nil {
		return err
	}
	if err := s.transactionThresholds.DeleteTransactionThresholds(r.Context(), service, name); err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return notFound("%s %q has no thresholds of its own", service, name)
		}
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
