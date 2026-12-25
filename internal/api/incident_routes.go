package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/sirius-io/sirius/internal/auth"
	"github.com/sirius-io/sirius/internal/incident"
	"github.com/sirius-io/sirius/internal/model"
)

// Incidents over HTTP: the list, the page, the timeline, the postmortem, and
// the annotations that put markers on every chart.
//
// Scoping is the rule alerts use, with one deliberate exception: an incident
// that names no service stays visible to everybody. An outage nobody attributed
// to a service is not an outage nobody may see, and hiding it would make a
// scoped console quieter than the instance actually is.

func (s *Server) incidentRoutes(mux *http.ServeMux) {
	if s.incidents == nil {
		return
	}

	s.route(mux, http.MethodGet, "/api/v1/incidents", auth.PermIncidentsRead, s.handleListIncidents)
	s.route(mux, http.MethodPost, "/api/v1/incidents", auth.PermIncidentsWrite, s.handleDeclareIncident)
	s.route(mux, http.MethodGet, "/api/v1/incidents/{id}", auth.PermIncidentsRead, s.handleGetIncident)
	s.route(mux, http.MethodPatch, "/api/v1/incidents/{id}", auth.PermIncidentsWrite, s.handleUpdateIncident)
	s.route(mux, http.MethodGet, "/api/v1/incidents/{id}/timeline", auth.PermIncidentsRead, s.handleIncidentTimeline)
	s.route(mux, http.MethodGet, "/api/v1/incidents/{id}/recovery", auth.PermIncidentsRead, s.handleIncidentRecovery)
	s.route(mux, http.MethodPost, "/api/v1/incidents/{id}/comments", auth.PermIncidentsWrite, s.handleCommentOnIncident)
	s.route(mux, http.MethodGet, "/api/v1/incidents/{id}/postmortem", auth.PermIncidentsRead, s.handleIncidentPostmortem)

	// Annotations are read with telemetry rather than with incidents: every
	// chart draws them, and a viewer who may see the chart may see why the
	// line moved. Writing one is the change-log permission, because a marker
	// and a change event are the same act — recording that somebody did
	// something to production.
	s.route(mux, http.MethodGet, "/api/v1/annotations", auth.PermTelemetryRead, s.handleListAnnotations)
	s.route(mux, http.MethodPost, "/api/v1/annotations", auth.PermChangesWrite, s.handleCreateAnnotation)
	s.route(mux, http.MethodDelete, "/api/v1/annotations/{id}", auth.PermChangesWrite, s.handleDeleteAnnotation)
}

// --- payloads ----------------------------------------------------------------

type incidentResponse struct {
	ID          int64  `json:"id"`
	Title       string `json:"title"`
	Status      string `json:"status"`
	Severity    string `json:"severity"`
	Service     string `json:"service,omitempty"`
	Environment string `json:"environment,omitempty"`
	Summary     string `json:"summary,omitempty"`
	// SummaryPhrase is Summary for the reader's language; absent for a
	// declared incident, whose summary is what its author wrote.
	SummaryPhrase *model.Phrase `json:"summary_phrase,omitempty"`
	AlertRuleID   int64         `json:"alert_rule_id,omitempty"`
	// Fingerprint links the incident back to the alert that opened it, so the
	// console can offer the alert's own page.
	Fingerprint  string `json:"fingerprint,omitempty"`
	AssigneeID   int64  `json:"assignee_id,omitempty"`
	AssigneeName string `json:"assignee,omitempty"`

	Impact    string `json:"impact,omitempty"`
	RootCause string `json:"root_cause,omitempty"`
	Lessons   string `json:"lessons,omitempty"`

	StartedAt      time.Time  `json:"started_at"`
	AcknowledgedAt *time.Time `json:"acknowledged_at,omitempty"`
	MitigatedAt    *time.Time `json:"mitigated_at,omitempty"`
	ResolvedAt     *time.Time `json:"resolved_at,omitempty"`
	// DurationSeconds is how long it lasted, or has lasted. Computed here so
	// an ongoing incident's duration does not depend on the reader's clock.
	DurationSeconds int `json:"duration_seconds"`
	// HasSnapshot says whether the frozen analysis exists, without shipping it
	// in every row of a list.
	HasSnapshot bool `json:"has_snapshot"`
}

type incidentEventResponse struct {
	ID         int64     `json:"id"`
	Kind       string    `json:"kind"`
	Actor      string    `json:"actor"`
	Text       string    `json:"text"`
	Metadata   any       `json:"metadata,omitempty"`
	OccurredAt time.Time `json:"occurred_at"`
}

type declareIncidentRequest struct {
	Title       string `json:"title"`
	Severity    string `json:"severity"`
	Service     string `json:"service"`
	Environment string `json:"environment"`
	Summary     string `json:"summary"`
	// StartedAt is optional: an incident declared twenty minutes in should say
	// when it actually started, and one declared as it happens should not have
	// to.
	StartedAt *time.Time `json:"started_at"`
}

// updateIncidentRequest is a patch: every field is a pointer, so "not sent"
// and "set to empty" are different requests. Clearing a root cause somebody
// wrote by accident has to be possible.
type updateIncidentRequest struct {
	Title        *string `json:"title"`
	Status       *string `json:"status"`
	Severity     *string `json:"severity"`
	AssigneeID   *int64  `json:"assignee_id"`
	AssigneeName *string `json:"assignee"`
	Impact       *string `json:"impact"`
	RootCause    *string `json:"root_cause"`
	Lessons      *string `json:"lessons"`
}

type commentRequest struct {
	Text string `json:"text"`
}

type annotationRequest struct {
	Service     string     `json:"service"`
	Environment string     `json:"environment"`
	Kind        string     `json:"kind"`
	Text        string     `json:"text"`
	Tags        []string   `json:"tags"`
	IncidentID  int64      `json:"incident_id"`
	OccurredAt  *time.Time `json:"occurred_at"`
	EndsAt      *time.Time `json:"ends_at"`
}

// --- incidents ---------------------------------------------------------------

func (s *Server) handleListIncidents(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	filter := incident.Filter{
		Service:  q.Get("service"),
		Services: principal(r).AllowedServices(),
	}
	if filter.Service != "" {
		if err := requireServiceInScope(r, filter.Service); err != nil {
			return err
		}
	}
	statuses, err := parseStatuses(q["status"])
	if err != nil {
		return err
	}
	filter.Statuses = statuses
	if limit, err := parseLimit(q); err != nil {
		return err
	} else {
		filter.Limit = limit
	}

	incidents, err := s.incidents.Incidents(r.Context(), filter)
	if err != nil {
		return incidentError(err)
	}
	now := s.now()
	response := make([]incidentResponse, 0, len(incidents))
	for _, one := range incidents {
		response = append(response, toIncidentResponse(one, now))
	}
	writeJSON(w, http.StatusOK, map[string]any{"incidents": response})
	return nil
}

// parseStatuses reads repeated ?status= parameters.
//
// Repeated rather than comma-separated, because the console's filter is a set
// of checkboxes and a URL that mirrors the form is one a person can edit.
func parseStatuses(raw []string) ([]incident.Status, error) {
	statuses := make([]incident.Status, 0, len(raw))
	for _, value := range raw {
		for _, part := range strings.Split(value, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			if part == "unresolved" {
				statuses = append(statuses, incident.UnresolvedStatuses()...)
				continue
			}
			status, err := incident.ParseStatus(part)
			if err != nil {
				return nil, badRequest("status: %q is not an incident status", part)
			}
			statuses = append(statuses, status)
		}
	}
	return statuses, nil
}

func (s *Server) handleDeclareIncident(w http.ResponseWriter, r *http.Request) error {
	var req declareIncidentRequest
	if err := decodeJSON(w, r, &req); err != nil {
		return err
	}
	if req.Service != "" {
		if err := requireServiceInScope(r, req.Service); err != nil {
			return err
		}
	}
	severity := incident.SeverityWarning
	if req.Severity != "" {
		parsed, err := incident.ParseSeverity(req.Severity)
		if err != nil {
			return badRequest("%s", err.Error())
		}
		severity = parsed
	}
	started := s.now()
	if req.StartedAt != nil {
		started = req.StartedAt.UTC()
	}

	actor := principal(r).Label()
	one := incident.Incident{
		Title: req.Title, Status: incident.StatusOpen, Severity: severity,
		Service: req.Service, Environment: req.Environment, Summary: req.Summary,
		StartedAt: started,
	}
	if err := one.Validate(); err != nil {
		return badRequest("%s", err.Error())
	}

	first := incident.DetectedEvent(one, req.Summary, started)
	// Declared, not detected: the timeline should say a person opened this.
	first.Actor = actor
	first.Text = "declared by " + actor
	if strings.TrimSpace(req.Summary) != "" {
		first.Text += ": " + strings.TrimSpace(req.Summary)
	}

	created, err := s.incidents.CreateIncident(r.Context(), one, first)
	if err != nil {
		return incidentError(err)
	}
	s.recordAudit(r, principal(r), "incident.declare", "incident",
		strconv.FormatInt(created.ID, 10), http.StatusCreated, map[string]any{"title": created.Title})
	writeJSON(w, http.StatusCreated, toIncidentResponse(created, s.now()))
	return nil
}

func (s *Server) handleGetIncident(w http.ResponseWriter, r *http.Request) error {
	one, err := s.visibleIncident(r)
	if err != nil {
		return err
	}
	response := struct {
		incidentResponse
		// The snapshot is served whole on the page, where it is the evidence,
		// and never in the list, where it would be a megabyte nobody reads.
		Snapshot any `json:"rca_snapshot,omitempty"`
	}{incidentResponse: toIncidentResponse(one, s.now())}
	if len(one.RCASnapshot) > 0 {
		response.Snapshot = one.RCASnapshot
	}
	writeJSON(w, http.StatusOK, response)
	return nil
}

// handleIncidentRecovery answers whether the fix worked, computed on read: the
// minutes after a fix are still arriving when the page is first opened.
func (s *Server) handleIncidentRecovery(w http.ResponseWriter, r *http.Request) error {
	one, err := s.visibleIncident(r)
	if err != nil {
		return err
	}
	recovery, read := one.PlanRecovery(s.now())
	if !read {
		writeJSON(w, http.StatusOK, recovery)
		return nil
	}
	// Split at the start of the incident, so each window comes back as one side
	// whatever builds served in it.
	side := func(window model.TimeRange) (model.Release, error) {
		releases, err := s.store.Releases(r.Context(), model.ReleaseFilter{
			Range: window, Service: one.Service, Environment: one.Environment, SplitAt: one.StartedAt,
		})
		if err != nil || len(releases) == 0 {
			return model.Release{}, err
		}
		return releases[0], nil
	}
	before, err := side(*recovery.Before)
	if err != nil {
		return err
	}
	after, err := side(*recovery.After)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, recovery.Judge(before, after))
	return nil
}

func (s *Server) handleUpdateIncident(w http.ResponseWriter, r *http.Request) error {
	one, err := s.visibleIncident(r)
	if err != nil {
		return err
	}
	var req updateIncidentRequest
	if err := decodeJSON(w, r, &req); err != nil {
		return err
	}

	actor := principal(r).Label()
	now := s.now()
	updated := one
	var events []incident.Event

	if req.Title != nil {
		updated.Title = *req.Title
	}
	if req.Severity != nil {
		severity, err := incident.ParseSeverity(*req.Severity)
		if err != nil {
			return badRequest("%s", err.Error())
		}
		updated.Severity = severity
	}
	if req.Impact != nil {
		updated.Impact = *req.Impact
	}
	if req.RootCause != nil {
		updated.RootCause = *req.RootCause
	}
	if req.Lessons != nil {
		updated.Lessons = *req.Lessons
	}
	if req.AssigneeID != nil || req.AssigneeName != nil {
		if req.AssigneeID != nil {
			updated.AssigneeID = *req.AssigneeID
		}
		if req.AssigneeName != nil {
			updated.AssigneeName = strings.TrimSpace(*req.AssigneeName)
		}
		events = append(events, incident.AssignedEvent(updated.AssigneeName, actor, now))
	}
	if req.Status != nil {
		status, err := incident.ParseStatus(*req.Status)
		if err != nil {
			return badRequest("%s", err.Error())
		}
		moved, err := updated.Transition(status, now)
		if err != nil {
			return badRequest("%s", err.Error())
		}
		events = append(events, incident.StatusEvent(one.Status, status, actor, now))
		updated = moved
	}

	saved, err := s.incidents.UpdateIncident(r.Context(), updated)
	if err != nil {
		return incidentError(err)
	}
	// The timeline rows follow the update rather than preceding it: a rejected
	// write must not leave a row saying it happened.
	for _, event := range events {
		if _, err := s.incidents.AppendEvent(r.Context(), saved.ID, event); err != nil {
			return incidentError(err)
		}
	}
	s.recordAudit(r, principal(r), "incident.update", "incident",
		strconv.FormatInt(saved.ID, 10), http.StatusOK, map[string]any{"status": string(saved.Status)})
	writeJSON(w, http.StatusOK, toIncidentResponse(saved, s.now()))
	return nil
}

func (s *Server) handleIncidentTimeline(w http.ResponseWriter, r *http.Request) error {
	one, err := s.visibleIncident(r)
	if err != nil {
		return err
	}
	events, err := s.incidents.Timeline(r.Context(), one.ID)
	if err != nil {
		return incidentError(err)
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": toEventResponses(events)})
	return nil
}

func (s *Server) handleCommentOnIncident(w http.ResponseWriter, r *http.Request) error {
	one, err := s.visibleIncident(r)
	if err != nil {
		return err
	}
	var req commentRequest
	if err := decodeJSON(w, r, &req); err != nil {
		return err
	}
	event, err := incident.CommentEvent(req.Text, principal(r).Label(), s.now())
	if err != nil {
		return badRequest("%s", err.Error())
	}
	saved, err := s.incidents.AppendEvent(r.Context(), one.ID, event)
	if err != nil {
		return incidentError(err)
	}
	writeJSON(w, http.StatusCreated, toEventResponse(saved))
	return nil
}

func (s *Server) handleIncidentPostmortem(w http.ResponseWriter, r *http.Request) error {
	one, err := s.visibleIncident(r)
	if err != nil {
		return err
	}
	events, err := s.incidents.Timeline(r.Context(), one.ID)
	if err != nil {
		return incidentError(err)
	}
	markdown := incident.Postmortem(one, events, s.now())

	// Markdown by default, because the point of the export is to be pasted
	// somewhere else. JSON is for the console, which renders it in place.
	if r.URL.Query().Get("format") == "json" {
		writeJSON(w, http.StatusOK, map[string]any{"markdown": markdown})
		return nil
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Content-Disposition",
		"attachment; filename=\"incident-"+strconv.FormatInt(one.ID, 10)+".md\"")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(markdown))
	return nil
}

// visibleIncident reads the incident named in the path, or reports it missing.
//
// Out of scope is a 404 rather than a 403, the same as everywhere else: saying
// "this incident exists but is not yours" says which services exist.
func (s *Server) visibleIncident(r *http.Request) (incident.Incident, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return incident.Incident{}, badRequest("id: %q is not an incident id", r.PathValue("id"))
	}
	one, err := s.incidents.Incident(r.Context(), id)
	if err != nil {
		return incident.Incident{}, incidentError(err)
	}
	if one.Service != "" {
		if err := requireServiceInScope(r, one.Service); err != nil {
			return incident.Incident{}, notFound("no such incident")
		}
	}
	one.RCASnapshot = snapshotWithin(one.RCASnapshot, principal(r).AllowedServices())
	return one, nil
}

// --- annotations -------------------------------------------------------------

func (s *Server) handleListAnnotations(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	window, err := parseTimeRange(q, s.now())
	if err != nil {
		return err
	}
	filter := model.AnnotationFilter{
		Range:       window,
		Service:     q.Get("service"),
		Services:    principal(r).AllowedServices(),
		Environment: q.Get("env"),
	}
	if filter.Service != "" {
		if err := requireServiceInScope(r, filter.Service); err != nil {
			return err
		}
	}
	if raw := q.Get("incident_id"); raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id <= 0 {
			return badRequest("incident_id: %q is not an incident id", raw)
		}
		filter.IncidentID = id
	}
	if limit, err := parseLimit(q); err != nil {
		return err
	} else {
		filter.Limit = limit
	}

	annotations, err := s.incidents.Annotations(r.Context(), filter)
	if err != nil {
		return incidentError(err)
	}
	writeJSON(w, http.StatusOK, map[string]any{"annotations": annotations})
	return nil
}

func (s *Server) handleCreateAnnotation(w http.ResponseWriter, r *http.Request) error {
	var req annotationRequest
	if err := decodeJSON(w, r, &req); err != nil {
		return err
	}
	if req.Service != "" {
		if err := requireServiceInScope(r, req.Service); err != nil {
			return err
		}
	}
	p := principal(r)
	annotation := model.Annotation{
		Service: req.Service, Environment: req.Environment, Kind: req.Kind,
		Text: req.Text, Tags: req.Tags, IncidentID: req.IncidentID,
		AuthorID: p.UserID, AuthorName: p.Label(),
		OccurredAt: s.now(), EndsAt: req.EndsAt,
	}
	if req.OccurredAt != nil {
		annotation.OccurredAt = req.OccurredAt.UTC()
	}
	if err := annotation.Validate(); err != nil {
		return badRequest("%s", err.Error())
	}

	created, err := s.incidents.CreateAnnotation(r.Context(), annotation)
	if err != nil {
		return incidentError(err)
	}
	writeJSON(w, http.StatusCreated, created)
	return nil
}

func (s *Server) handleDeleteAnnotation(w http.ResponseWriter, r *http.Request) error {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return badRequest("id: %q is not an annotation id", r.PathValue("id"))
	}
	if err := s.incidents.DeleteAnnotation(r.Context(), id); err != nil {
		return incidentError(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// --- mapping -----------------------------------------------------------------

func toIncidentResponse(one incident.Incident, now time.Time) incidentResponse {
	return incidentResponse{
		ID: one.ID, Title: one.Title, Status: string(one.Status), Severity: string(one.Severity),
		Service: one.Service, Environment: one.Environment, Summary: one.Summary,
		SummaryPhrase: one.SummaryPhrase,
		AlertRuleID:   one.AlertRuleID, Fingerprint: one.Fingerprint,
		AssigneeID: one.AssigneeID, AssigneeName: one.AssigneeName,
		Impact: one.Impact, RootCause: one.RootCause, Lessons: one.Lessons,
		StartedAt: one.StartedAt, AcknowledgedAt: one.AcknowledgedAt,
		MitigatedAt: one.MitigatedAt, ResolvedAt: one.ResolvedAt,
		DurationSeconds: int(one.Duration(now).Seconds()),
		HasSnapshot:     len(one.RCASnapshot) > 0,
	}
}

func toEventResponses(events []incident.Event) []incidentEventResponse {
	out := make([]incidentEventResponse, 0, len(events))
	for _, event := range events {
		out = append(out, toEventResponse(event))
	}
	return out
}

func toEventResponse(event incident.Event) incidentEventResponse {
	response := incidentEventResponse{
		ID: event.ID, Kind: string(event.Kind), Actor: event.Actor,
		Text: event.Text, OccurredAt: event.OccurredAt,
	}
	if len(event.Metadata) > 0 {
		response.Metadata = event.Metadata
	}
	return response
}

func incidentError(err error) error {
	switch {
	case errors.Is(err, model.ErrNotFound):
		return notFound("no such incident")
	case errors.Is(err, model.ErrInvalid):
		return badRequest("%s", err.Error())
	case errors.Is(err, model.ErrConflict):
		return &httpError{status: http.StatusConflict, code: "conflict",
			message: "an incident is already open for that alert"}
	default:
		return err
	}
}
