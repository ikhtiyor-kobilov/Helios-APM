package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/code"
	"github.com/helios-io/helios/internal/incident"
	"github.com/helios-io/helios/internal/investigate"
	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/playbook"
	"io"
	"net/http"
)

// The incident-engineering endpoints.
//
// Every read is served from what the worker computed: an investigation is a
// window of spans, six detectors per series and a graph, and computing it on a
// request thread is the one thing this phase is not allowed to do. `POST
// /investigate` enqueues and hands back the current state; the console follows
// the existing SSE stream for the update.
//
// The per-service endpoints — DNA, health, explain, playbook — are the
// exception, and deliberately so: each is two or three bounded queries about
// one named service, which is the same cost as the service page beside them.

func (s *Server) investigationRoutes(mux *http.ServeMux) {
	if s.investigator != nil {
		s.route(mux, http.MethodGet, "/api/v1/issues", auth.PermTelemetryRead, s.handleIssues)
		s.route(mux, http.MethodGet, "/api/v1/issues/{fingerprint}", auth.PermTelemetryRead, s.handleIssue)
		s.route(mux, http.MethodGet, "/api/v1/anomalies", auth.PermTelemetryRead, s.handleAnomalies)
		s.route(mux, http.MethodGet, "/api/v1/predictions", auth.PermTelemetryRead, s.handlePredictions)
		s.route(mux, http.MethodGet, "/api/v1/services/{name}/dna", auth.PermTelemetryRead, s.handleServiceDNA)
		s.route(mux, http.MethodGet, "/api/v1/services/{name}/health", auth.PermTelemetryRead, s.handleServiceHealth)
		s.route(mux, http.MethodGet, "/api/v1/services/{name}/explain", auth.PermTelemetryRead, s.handleServiceExplain)
		s.route(mux, http.MethodGet, "/api/v1/services/{name}/playbook", auth.PermTelemetryRead, s.handleServicePlaybook)
		// A simulation is a POST because it carries a scenario, not because it
		// changes anything: it is a dry run over the observed topology and
		// there is no adapter in this build that could make it otherwise.
		s.route(mux, http.MethodPost, "/api/v1/simulations", auth.PermTelemetryRead, s.handleSimulate)
	}

	// The incident sub-resources need both an incident store to resolve the
	// incident and an investigation store to read what was computed about it.
	if s.incidents == nil || s.investigations == nil {
		return
	}
	s.route(mux, http.MethodGet, "/api/v1/incidents/{id}/investigation", auth.PermIncidentsRead, s.handleIncidentInvestigation)
	s.route(mux, http.MethodGet, "/api/v1/incidents/{id}/root-cause", auth.PermIncidentsRead, s.handleIncidentRootCause)
	s.route(mux, http.MethodGet, "/api/v1/incidents/{id}/evidence", auth.PermIncidentsRead, s.handleIncidentEvidence)
	s.route(mux, http.MethodGet, "/api/v1/incidents/{id}/causal-graph", auth.PermIncidentsRead, s.handleIncidentGraph)
	s.route(mux, http.MethodGet, "/api/v1/incidents/{id}/blast-radius", auth.PermIncidentsRead, s.handleIncidentBlastRadius)
	s.route(mux, http.MethodGet, "/api/v1/incidents/{id}/playbook", auth.PermIncidentsRead, s.handleIncidentPlaybook)
	s.route(mux, http.MethodGet, "/api/v1/incidents/{id}/similar", auth.PermIncidentsRead, s.handleIncidentSimilar)
	s.route(mux, http.MethodGet, "/api/v1/incidents/{id}/autopsy", auth.PermIncidentsRead, s.handleIncidentAutopsy)
	s.route(mux, http.MethodPost, "/api/v1/incidents/{id}/investigate", auth.PermIncidentsWrite, s.handleInvestigate)
}

// --- issues ------------------------------------------------------------------

func (s *Server) handleIssues(w http.ResponseWriter, r *http.Request) error {
	filter, err := s.issueFilter(r)
	if err != nil {
		return err
	}
	issues, err := s.investigator.Issues(r.Context(), filter)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"range": filter.Range, "issues": issues})
	return nil
}

func (s *Server) handleIssue(w http.ResponseWriter, r *http.Request) error {
	filter, err := s.issueFilter(r)
	if err != nil {
		return err
	}
	filter.Fingerprint = r.PathValue("fingerprint")

	issues, err := s.investigator.Issues(r.Context(), filter)
	if err != nil {
		return err
	}
	if len(issues) == 0 {
		return notFound("no issue %s in this window", filter.Fingerprint)
	}
	writeJSON(w, http.StatusOK, issues[0])
	return nil
}

func (s *Server) issueFilter(r *http.Request) (model.IssueFilter, error) {
	q := r.URL.Query()
	window, err := parseTimeRange(q, s.now())
	if err != nil {
		return model.IssueFilter{}, err
	}
	limit, err := parseLimit(q)
	if err != nil {
		return model.IssueFilter{}, err
	}
	if service := q.Get("service"); service != "" {
		if err := requireServiceInScope(r, service); err != nil {
			return model.IssueFilter{}, err
		}
	}
	return model.IssueFilter{
		Range:           window,
		Service:         q.Get("service"),
		Environment:     q.Get("env"),
		Endpoint:        q.Get("endpoint"),
		Limit:           limit,
		AllowedServices: principal(r).AllowedServices(),
	}, nil
}

// --- anomalies, predictions --------------------------------------------------

func (s *Server) handleAnomalies(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	window, err := parseTimeRange(q, s.now())
	if err != nil {
		return err
	}
	service := q.Get("service")
	if service != "" {
		if err := requireServiceInScope(r, service); err != nil {
			return err
		}
	}

	anomalies, err := s.investigator.Anomalies(r.Context(), service, q.Get("env"), window, principal(r).AllowedServices())
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"range": window, "anomalies": anomalies})
	return nil
}

func (s *Server) handlePredictions(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	window, err := parseTimeRange(q, s.now())
	if err != nil {
		return err
	}
	predictions, err := s.investigator.Predictions(r.Context(), q.Get("env"), window, principal(r).AllowedServices())
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"range": window, "predictions": predictions})
	return nil
}

// --- per service --------------------------------------------------------------

// serviceRequest resolves the three things every per-service endpoint needs,
// including the scope check, so no handler can forget it.
func (s *Server) serviceRequest(r *http.Request) (string, string, model.TimeRange, error) {
	name := r.PathValue("name")
	if name == "" {
		return "", "", model.TimeRange{}, badRequest("a service name is required")
	}
	if err := requireServiceInScope(r, name); err != nil {
		return "", "", model.TimeRange{}, err
	}
	window, err := parseTimeRange(r.URL.Query(), s.now())
	if err != nil {
		return "", "", model.TimeRange{}, err
	}
	return name, r.URL.Query().Get("env"), window, nil
}

func (s *Server) handleServiceDNA(w http.ResponseWriter, r *http.Request) error {
	name, env, window, err := s.serviceRequest(r)
	if err != nil {
		return err
	}
	profile, err := s.investigator.DNA(r.Context(), name, env, window, principal(r).AllowedServices())
	if err != nil {
		return investigationError(err)
	}
	writeJSON(w, http.StatusOK, profile)
	return nil
}

func (s *Server) handleServiceHealth(w http.ResponseWriter, r *http.Request) error {
	name, env, window, err := s.serviceRequest(r)
	if err != nil {
		return err
	}
	health, err := s.investigator.Health(r.Context(), name, env, window, principal(r).AllowedServices())
	if err != nil {
		return investigationError(err)
	}
	writeJSON(w, http.StatusOK, health)
	return nil
}

func (s *Server) handleServiceExplain(w http.ResponseWriter, r *http.Request) error {
	name, env, window, err := s.serviceRequest(r)
	if err != nil {
		return err
	}
	explanation, err := s.investigator.ExplainService(r.Context(), name, env, window, principal(r).AllowedServices())
	if err != nil {
		return investigationError(err)
	}
	writeJSON(w, http.StatusOK, explanation)
	return nil
}

func (s *Server) handleServicePlaybook(w http.ResponseWriter, r *http.Request) error {
	name, env, window, err := s.serviceRequest(r)
	if err != nil {
		return err
	}
	books, err := s.investigator.Playbooks(r.Context(), name, env, window, principal(r).AllowedServices())
	if err != nil {
		return investigationError(err)
	}
	writeJSON(w, http.StatusOK, map[string]any{"service": name, "playbooks": books})
	return nil
}

// simulationRequest is the "what if" body.
type simulationRequest struct {
	Target string `json:"target"`
	Mode   string `json:"mode"`
	Env    string `json:"env"`
	From   string `json:"from"`
	To     string `json:"to"`
}

func (s *Server) handleSimulate(w http.ResponseWriter, r *http.Request) error {
	var body simulationRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequestBody))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		return badRequest("body: %s", err)
	}

	q := r.URL.Query()
	target := firstNonEmpty(body.Target, q.Get("target"))
	if target == "" {
		return badRequest("target is required")
	}
	window, err := parseTimeRange(q, s.now())
	if err != nil {
		return err
	}

	simulation, err := s.investigator.Simulate(r.Context(), target,
		firstNonEmpty(body.Mode, q.Get("mode")), firstNonEmpty(body.Env, q.Get("env")),
		window, principal(r).AllowedServices())
	if err != nil {
		return investigationError(err)
	}
	writeJSON(w, http.StatusOK, simulation)
	return nil
}

// --- incident sub-resources ----------------------------------------------------

// visibleInvestigation resolves the incident, checks the caller may see it, and
// returns what was computed about it.
//
// The 404 for a missing investigation is deliberate and is not the same as an
// empty one: "nothing has analysed this yet" and "the analysis found nothing"
// are different facts, and only the first is fixed by pressing Investigate.
func (s *Server) visibleInvestigation(r *http.Request) (incident.Incident, investigate.Investigation, error) {
	one, err := s.visibleIncident(r)
	if err != nil {
		return incident.Incident{}, investigate.Investigation{}, err
	}
	stored, err := s.investigations.LatestInvestigation(r.Context(), one.ID)
	if errors.Is(err, model.ErrNotFound) {
		return one, investigate.Investigation{}, notFound(
			"incident %d has not been investigated yet", one.ID)
	}
	if err != nil {
		return incident.Incident{}, investigate.Investigation{}, err
	}
	return one, stored, nil
}

func (s *Server) handleIncidentInvestigation(w http.ResponseWriter, r *http.Request) error {
	_, stored, err := s.visibleInvestigation(r)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, stored)
	return nil
}

func (s *Server) handleIncidentRootCause(w http.ResponseWriter, r *http.Request) error {
	_, stored, err := s.visibleInvestigation(r)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"root_cause":      stored.RootCause,
		"candidates":      stored.Candidates,
		"weights":         stored.Weights,
		"explanation":     stored.Explanation,
		"first_bad_event": stored.FirstBad,
		"computed_at":     stored.ComputedAt,
		"engine":          stored.Engine,
	})
	return nil
}

func (s *Server) handleIncidentEvidence(w http.ResponseWriter, r *http.Request) error {
	_, stored, err := s.visibleInvestigation(r)
	if err != nil {
		return err
	}
	evidence := []model.Evidence{}
	if stored.RootCause != nil {
		evidence = stored.RootCause.Evidence
	}
	evidence = append(evidence, s.codeEvidence(r, stored)...)
	writeJSON(w, http.StatusOK, map[string]any{
		"evidence":  evidence,
		"issues":    stored.Issues,
		"anomalies": stored.Anomalies,
	})
	return nil
}

// codeEvidenceLimit is how many source locations join the evidence list. Two:
// the list is read top to bottom during an incident, and a third line nobody
// reaches costs the measurement that produced it.
const codeEvidenceLimit = 2

// codeEvidence is the runtime-to-code join, expressed as evidence rather than
// as a separate document.
//
// The code tab still exists and still carries the diff, the blame and the
// static findings. What belongs here is the one fact the evidence list is
// missing without it: which source line the failing traffic actually ran. It
// is best-effort — an instance with no repository configured has an evidence
// list that is shorter, not one that fails.
func (s *Server) codeEvidence(r *http.Request, stored investigate.Investigation) []model.Evidence {
	if s.codeIntel == nil || stored.RootCause == nil {
		return nil
	}
	service := stored.RootCause.Service
	if service == "" {
		return nil
	}
	if err := requireServiceInScope(r, service); err != nil {
		return nil
	}

	analysis, err := s.codeIntel.Analyze(r.Context(), code.AnalyzeRequest{
		Service: service, Environment: stored.Environment,
		From: stored.Range.From, To: stored.Range.To,
		AllowedServices: principal(r).AllowedServices(),
	})
	if err != nil {
		// Not configured, not indexed, or the repository moved. None of those
		// makes the runtime evidence beside it any less true.
		return nil
	}

	out := make([]model.Evidence, 0, codeEvidenceLimit)
	for _, hotspot := range analysis.Hotspots {
		if len(out) == codeEvidenceLimit {
			break
		}
		out = append(out, model.Evidence{
			Kind:     model.EvidenceCodeHotspot,
			Source:   fmt.Sprintf("%s:%d", hotspot.File, hotspot.Line),
			Actual:   hotspot.Score,
			Relation: model.RelationSupports,
			Summary:  hotspotSummary(hotspot),
		})
	}
	return out
}

// hotspotSummary is the sentence on the card. The scorer's own explanation
// where it has one, and the counts behind the score otherwise: a card that
// says only "88" is a number nobody can check.
func hotspotSummary(hotspot code.Hotspot) string {
	if hotspot.Explanation != "" {
		return hotspot.Explanation
	}
	where := hotspot.Function
	if where == "" {
		where = hotspot.File
	}
	if hotspot.Executions > 0 {
		return fmt.Sprintf("%s ran %d times in the window and failed %d of them",
			where, hotspot.Executions, hotspot.Errors)
	}
	return fmt.Sprintf("%s carries %d of the window's errors", where, hotspot.Errors)
}

func (s *Server) handleIncidentGraph(w http.ResponseWriter, r *http.Request) error {
	_, stored, err := s.visibleInvestigation(r)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, stored.Graph)
	return nil
}

func (s *Server) handleIncidentBlastRadius(w http.ResponseWriter, r *http.Request) error {
	_, stored, err := s.visibleInvestigation(r)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"blast_radius": stored.Blast,
		"severity":     stored.Severity,
	})
	return nil
}

func (s *Server) handleIncidentPlaybook(w http.ResponseWriter, r *http.Request) error {
	_, stored, err := s.visibleInvestigation(r)
	if err != nil {
		return err
	}
	books := stored.Playbooks
	if books == nil {
		books = []playbook.Playbook{}
	}
	// actions_enabled tells the console whether a step can be sent to the
	// runbook endpoint or only read: a button that always fails is worse
	// than none.
	writeJSON(w, http.StatusOK, map[string]any{"playbooks": books, "actions_enabled": s.actions.Enabled()})
	return nil
}

func (s *Server) handleIncidentSimilar(w http.ResponseWriter, r *http.Request) error {
	_, stored, err := s.visibleInvestigation(r)
	if err != nil {
		return err
	}
	similar := stored.Similar
	if similar == nil {
		similar = []model.SimilarIncident{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"similar_incidents": similar})
	return nil
}

func (s *Server) handleIncidentAutopsy(w http.ResponseWriter, r *http.Request) error {
	one, stored, err := s.visibleInvestigation(r)
	if err != nil {
		return err
	}

	in := investigate.AutopsyInput{
		Investigation: stored,
		Title:         one.Title,
		Status:        string(one.Status),
		StartedAt:     one.StartedAt,
		ResolvedAt:    one.ResolvedAt,
		Impact:        one.Impact,
		RootCause:     one.RootCause,
		Lessons:       one.Lessons,
	}
	if one.AcknowledgedAt != nil {
		in.DetectedAt = *one.AcknowledgedAt
	}
	// The coverage half is only filled in when both control-plane stores are
	// present. Without them the report says it did not check, rather than
	// asserting that nothing exists.
	if alerted, objectives, ok := s.coverage(r); ok {
		in.AlertedServices, in.SLOServices, in.KnownCoverage = alerted, objectives, true
	}

	writeJSON(w, http.StatusOK, investigate.GenerateAutopsy(in))
	return nil
}

// coverage lists which services already have an alert rule and which have an
// objective, for the autopsy's two "what was missing" sections.
func (s *Server) coverage(r *http.Request) ([]string, []string, bool) {
	if s.alerts == nil || s.slos == nil {
		return nil, nil, false
	}
	rules, err := s.alerts.Rules(r.Context())
	if err != nil {
		s.logger.Warn("autopsy: alert rules unavailable", "error", err)
		return nil, nil, false
	}
	objectives, err := s.slos.SLOs(r.Context())
	if err != nil {
		s.logger.Warn("autopsy: objectives unavailable", "error", err)
		return nil, nil, false
	}

	alerted := make([]string, 0, len(rules))
	for _, rule := range rules {
		if rule.Service != "" {
			alerted = append(alerted, rule.Service)
		}
	}
	covered := make([]string, 0, len(objectives))
	for _, objective := range objectives {
		covered = append(covered, objective.Service)
	}
	return alerted, covered, true
}

// handleInvestigate asks for a fresh analysis and answers with what is stored
// now.
//
// It is 202 rather than 200: the answer in the body is the previous one, and a
// caller that treats it as the result of its own request would render a stale
// investigation as a fresh one.
func (s *Server) handleInvestigate(w http.ResponseWriter, r *http.Request) error {
	one, err := s.visibleIncident(r)
	if err != nil {
		return err
	}
	if s.investigationQueue == nil {
		return &httpError{
			status:  http.StatusServiceUnavailable,
			code:    codeUnavailable,
			message: "no investigation worker is running on this instance",
		}
	}
	if !s.investigationQueue.Request(one.ID) {
		return &httpError{
			status:  http.StatusServiceUnavailable,
			code:    codeUnavailable,
			message: "the investigation queue is full; the worker is behind",
		}
	}

	response := map[string]any{
		"incident_id": one.ID,
		"queued":      true,
		"queued_at":   s.now(),
	}
	if stored, err := s.investigations.LatestInvestigation(r.Context(), one.ID); err == nil {
		response["current"] = stored
	}
	writeJSON(w, http.StatusAccepted, response)
	return nil
}

// investigationError maps the engine's failures onto statuses. A service with
// no telemetry in the window is a 404, not a 500: nothing broke.
func investigationError(err error) error {
	if errors.Is(err, model.ErrNotFound) {
		return notFound("%s", err)
	}
	return err
}

// Compile-time assertions that the engine and the worker satisfy what the
// server asks for. Discovering this at wiring time instead would mean a
// deployment that starts and then 404s every one of these routes.
var (
	_ Investigator       = (*investigate.Engine)(nil)
	_ InvestigationQueue = (*investigate.Worker)(nil)
)
