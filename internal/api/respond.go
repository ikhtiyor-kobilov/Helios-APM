package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/helios-io/helios/internal/model"
)

// errorBody is the one shape every failure takes. A console that has to parse
// two different error formats will get one of them wrong.
type errorBody struct {
	Error errorDetail `json:"error"`
}

type errorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	// RequestID is the response's X-Request-ID, repeated here because an
	// error body is what gets pasted into a chat and a header is not.
	RequestID string `json:"request_id,omitempty"`
}

// Error codes returned by the API.
const (
	codeBadRequest       = "bad_request"
	codeNotFound         = "not_found"
	codeConflict         = "conflict"
	codeMethodNotAllowed = "method_not_allowed"
	codeUnavailable      = "unavailable"
	codeInternal         = "internal"
	codeQueryBudget      = "query_budget"
	codeQueryTimeout     = "query_timeout"
)

// httpError is a failure the caller can act on, so its message is safe to
// return. Anything else becomes a generic 500.
type httpError struct {
	status  int
	code    string
	message string
}

func (e *httpError) Error() string { return e.message }

func badRequest(format string, args ...any) *httpError {
	return &httpError{status: http.StatusBadRequest, code: codeBadRequest, message: fmt.Sprintf(format, args...)}
}

func notFound(format string, args ...any) *httpError {
	return &httpError{status: http.StatusNotFound, code: codeNotFound, message: fmt.Sprintf(format, args...)}
}

// conflict is for a request that is well formed and refused by the state it
// arrived at — a purge before the service was retired, not a purge spelled
// wrong. The two are different answers and a caller acts on them differently.
func conflict(format string, args ...any) *httpError {
	return &httpError{status: http.StatusConflict, code: codeConflict, message: fmt.Sprintf(format, args...)}
}

// writeJSON sends a value as the whole response body.
func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		// The status line is already gone; all that is left is to stop.
		slog.Default().Warn("response encode failed", "error", err)
	}
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, errorBody{Error: errorDetail{Code: code, Message: message, RequestID: w.Header().Get(requestIDHeader)}})
}

// respondError maps an error to a status.
//
// Only errors the API constructed itself reach the caller intact. A store
// failure carries connection strings and table names, so it goes to the log and
// the caller gets a sentence that says something broke.
func (s *Server) respondError(w http.ResponseWriter, r *http.Request, err error) {
	var apiErr *httpError
	switch {
	case errors.As(err, &apiErr):
		writeError(w, apiErr.status, apiErr.code, apiErr.message)
	case errors.Is(err, model.ErrNotFound):
		writeError(w, http.StatusNotFound, codeNotFound, "not found")
	case errors.Is(err, model.ErrQueryBudget):
		// A valid question that reads more than one request may. The
		// sentence says what to do; the store's words go to the log.
		s.logger.Warn("query over the read budget",
			"method", r.Method, "path", r.URL.Path, "request_id", w.Header().Get(requestIDHeader), "error", err)
		writeError(w, http.StatusUnprocessableEntity, codeQueryBudget,
			"this question reads more data than one request may; narrow the time window, the service or the filters")
	case errors.Is(err, model.ErrQueryTimeout):
		s.logger.Warn("query over the time limit",
			"method", r.Method, "path", r.URL.Path, "request_id", w.Header().Get(requestIDHeader), "error", err)
		writeError(w, http.StatusServiceUnavailable, codeQueryTimeout,
			"the query took longer than allowed; try again, or narrow the time window")
	case r.Context().Err() != nil:
		// The client went away — a page navigated off, a tab closed — and the
		// query was cancelled under it. Nothing failed that anybody can fix,
		// and at ERROR these were 242 of the 243 lines a short session of
		// clicking through the console left in the log.
		s.logger.Debug("request abandoned by the client",
			"method", r.Method, "path", r.URL.Path, "error", err)
		writeError(w, http.StatusServiceUnavailable, codeUnavailable,
			"the request was cancelled")
	default:
		s.logger.Error("request failed",
			"method", r.Method, "path", r.URL.Path, "request_id", w.Header().Get(requestIDHeader), "error", err)
		writeError(w, http.StatusInternalServerError, codeInternal,
			"the request could not be completed")
	}
}
