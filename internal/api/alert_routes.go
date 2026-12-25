package api

import (
	"context"
	"errors"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sirius-io/sirius/internal/alerting"
	"github.com/sirius-io/sirius/internal/auth"
	"github.com/sirius-io/sirius/internal/i18n"
	"github.com/sirius-io/sirius/internal/model"
	"github.com/sirius-io/sirius/internal/notify"
)

// Alerting over HTTP: the rules, what is firing, the silences, and the channels
// it is delivered to.
//
// Everything here is scoped the way telemetry is. An alert names a service, and
// a caller who may not see the service may not see the alert either — including
// the fact that one exists, which is why a fingerprint outside the scope is a
// 404 rather than a 403.

func (s *Server) alertRoutes(mux *http.ServeMux) {
	if s.alerts == nil {
		return
	}

	s.route(mux, http.MethodGet, "/api/v1/alerts", auth.PermAlertsRead, s.handleListAlerts)
	s.route(mux, http.MethodPost, "/api/v1/alerts/{fingerprint}/ack", auth.PermAlertsAck, s.handleAckAlert)
	s.route(mux, http.MethodGet, "/api/v1/alerts/{fingerprint}/cause", auth.PermAlertsRead, s.handleAlertCause)

	// Rules and silences are siblings of /alerts rather than children of it.
	// A child would make "/alerts/{fingerprint}" and "/alerts/rules" the same
	// shape to the router, and one of them would shadow the other depending on
	// which was registered first.
	s.route(mux, http.MethodGet, "/api/v1/alert-rules", auth.PermAlertsRead, s.handleListRules)
	s.route(mux, http.MethodPost, "/api/v1/alert-rules", auth.PermAlertsWrite, s.handleCreateRule)
	s.route(mux, http.MethodPut, "/api/v1/alert-rules/{id}", auth.PermAlertsWrite, s.handleUpdateRule)
	s.route(mux, http.MethodDelete, "/api/v1/alert-rules/{id}", auth.PermAlertsWrite, s.handleDeleteRule)

	s.route(mux, http.MethodGet, "/api/v1/silences", auth.PermAlertsRead, s.handleListSilences)
	s.route(mux, http.MethodPost, "/api/v1/silences", auth.PermAlertsWrite, s.handleCreateSilence)
	s.route(mux, http.MethodDelete, "/api/v1/silences/{id}", auth.PermAlertsWrite, s.handleDeleteSilence)

	s.route(mux, http.MethodGet, "/api/v1/alert-policies", auth.PermAlertsRead, s.handleListPolicies)
	s.route(mux, http.MethodPost, "/api/v1/alert-policies", auth.PermAlertsWrite, s.handleSavePolicy)
	s.route(mux, http.MethodPut, "/api/v1/alert-policies/{id}", auth.PermAlertsWrite, s.handleSavePolicy)
	s.route(mux, http.MethodDelete, "/api/v1/alert-policies/{id}", auth.PermAlertsWrite, s.handleDeletePolicy)

	s.route(mux, http.MethodGet, "/api/v1/channels", auth.PermChannelsRead, s.handleListChannels)
	s.route(mux, http.MethodPost, "/api/v1/channels", auth.PermChannelsWrite, s.handleCreateChannel)
	s.route(mux, http.MethodPut, "/api/v1/channels/{id}", auth.PermChannelsWrite, s.handleUpdateChannel)
	s.route(mux, http.MethodDelete, "/api/v1/channels/{id}", auth.PermChannelsWrite, s.handleDeleteChannel)
	s.route(mux, http.MethodPost, "/api/v1/channels/{id}/test", auth.PermChannelsWrite, s.handleTestChannel)
	s.route(mux, http.MethodGet, "/api/v1/channel-preview", auth.PermChannelsRead, s.handleTestPreview)
	// Same reason: "/channels/deliveries" would collide with "/channels/{id}".
	s.route(mux, http.MethodGet, "/api/v1/notifications", auth.PermChannelsRead, s.handleListDeliveries)
}

// --- payloads ----------------------------------------------------------------

type alertResponse struct {
	Fingerprint string `json:"fingerprint"`
	RuleID      int64  `json:"rule_id"`
	Rule        string `json:"rule"`
	Severity    string `json:"severity"`
	Service     string `json:"service"`
	Environment string `json:"environment,omitempty"`
	Operation   string `json:"operation,omitempty"`
	// Scope is a health rule's: what Service names. For a database rule it is
	// a database, and a link to a service page by that name opens nothing.
	Scope   string `json:"scope,omitempty"`
	Phase   string `json:"phase"`
	Summary string `json:"summary"`
	// SummaryPhrase is Summary for the reader's language; absent where the
	// sentence has no catalogue form.
	SummaryPhrase  *model.Phrase `json:"summary_phrase,omitempty"`
	Value          float64       `json:"value"`
	Since          time.Time     `json:"since"`
	FiringSince    *time.Time    `json:"firing_since,omitempty"`
	AcknowledgedAt *time.Time    `json:"acknowledged_at,omitempty"`
	AcknowledgedBy string        `json:"acknowledged_by,omitempty"`
	// Silenced says why nobody was told, which is the question asked of an
	// alert that is firing while the chat is quiet.
	Silenced       string `json:"silenced,omitempty"`
	SilencedReason string `json:"silenced_reason,omitempty"`
}

type ruleResponse struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	Service     string `json:"service"`
	Environment string `json:"environment"`
	Operation   string `json:"operation,omitempty"`
	Severity    string `json:"severity"`
	Enabled     bool   `json:"enabled"`
	// Origin is "automatic" for a rule discovery provisioned.
	Origin               string              `json:"origin"`
	ForSeconds           int                 `json:"for_seconds"`
	EscalateAfterSeconds int                 `json:"escalate_after_seconds"`
	ResolveAfterSeconds  int                 `json:"resolve_after_seconds"`
	RepeatEverySeconds   int                 `json:"repeat_every_seconds"`
	Definition           alerting.Definition `json:"definition"`
	ChannelIDs           []int64             `json:"channel_ids"`
	EscalationChannelIDs []int64             `json:"escalation_channel_ids"`
}

type ruleRequest struct {
	Name                 string              `json:"name"`
	Kind                 string              `json:"kind"`
	Service              string              `json:"service"`
	Environment          string              `json:"environment"`
	Operation            string              `json:"operation"`
	Severity             string              `json:"severity"`
	Enabled              *bool               `json:"enabled"`
	ForSeconds           int                 `json:"for_seconds"`
	EscalateAfterSeconds int                 `json:"escalate_after_seconds"`
	ResolveAfterSeconds  int                 `json:"resolve_after_seconds"`
	RepeatEverySeconds   int                 `json:"repeat_every_seconds"`
	Definition           alerting.Definition `json:"definition"`
	ChannelIDs           []int64             `json:"channel_ids"`
	EscalationChannelIDs []int64             `json:"escalation_channel_ids"`
}

type silenceRequest struct {
	Reason      string `json:"reason"`
	Service     string `json:"service"`
	Environment string `json:"environment"`
	Operation   string `json:"operation"`
	RuleID      int64  `json:"rule_id"`
	Severity    string `json:"severity"`
	// Minutes is the simple case: silence this for a while, starting now.
	Minutes    int        `json:"minutes"`
	StartsAt   *time.Time `json:"starts_at"`
	EndsAt     *time.Time `json:"ends_at"`
	Recurrence string     `json:"recurrence"`
	Weekdays   []int      `json:"weekdays"`
	DailyStart string     `json:"daily_start"`
	DailyEnd   string     `json:"daily_end"`
	// Maintenance: no incident opens while it is in force (alerting.Silence).
	Maintenance bool `json:"maintenance"`
	// TimeZone is the IANA zone a weekly window's times are in.
	TimeZone string `json:"time_zone"`
}

type channelRequest struct {
	Name    string         `json:"name"`
	Kind    string         `json:"kind"`
	Config  map[string]any `json:"config"`
	Enabled *bool          `json:"enabled"`
}

func toRuleResponse(rule alerting.Rule) ruleResponse {
	return ruleResponse{
		ID: rule.ID, Name: rule.Name, Kind: string(rule.Kind), Service: rule.Service,
		Environment: rule.Environment, Operation: rule.Operation, Severity: string(rule.Severity),
		Enabled: rule.Enabled, ForSeconds: int(rule.For.Seconds()), Origin: string(rule.Origin),
		EscalateAfterSeconds: int(rule.EscalateAfter.Seconds()), Definition: rule.Definition,
		ResolveAfterSeconds: int(rule.ResolveAfter.Seconds()), RepeatEverySeconds: int(rule.RepeatEvery.Seconds()),
		ChannelIDs: orEmpty(rule.ChannelIDs), EscalationChannelIDs: orEmpty(rule.EscalationChannelIDs),
	}
}

// orEmpty renders a missing list as [] rather than null: the console maps over
// these, and null is the shape that produces a blank screen and no error.
func orEmpty(ids []int64) []int64 {
	if ids == nil {
		return []int64{}
	}
	return ids
}

// --- alerts ------------------------------------------------------------------

func (s *Server) handleListAlerts(w http.ResponseWriter, r *http.Request) error {
	includeResolved := r.URL.Query().Get("include") == "all"
	states, err := s.alerts.Alerts(r.Context(), includeResolved, 0)
	if err != nil {
		return err
	}
	rules, err := s.alerts.Rules(r.Context())
	if err != nil {
		return err
	}
	silences, err := s.alerts.Silences(r.Context())
	if err != nil {
		return err
	}

	byID := make(map[int64]alerting.Rule, len(rules))
	for _, rule := range rules {
		byID[rule.ID] = rule
	}

	now := s.now()
	allowed, err := s.viewServices(r)
	if err != nil {
		return err
	}
	out := make([]alertResponse, 0, len(states))
	for _, state := range states {
		if !serviceVisible(allowed, state.Service) {
			continue
		}
		rule := byID[state.RuleID]
		response := alertResponse{
			Fingerprint: state.Fingerprint, RuleID: state.RuleID, Rule: rule.Name,
			Severity: string(rule.Severity), Service: state.Service, Environment: state.Environment,
			Operation: state.Operation, Scope: string(rule.Definition.Scope),
			Phase: string(state.Phase), Summary: state.Summary, SummaryPhrase: state.SummaryPhrase,
			Value: state.Value, Since: state.Since, FiringSince: state.FiringSince,
			AcknowledgedAt: state.AcknowledgedAt, AcknowledgedBy: state.AcknowledgedBy,
		}
		if silence, ok := alerting.FirstSilencing(silences, state, rule, now); ok {
			response.Silenced, response.SilencedReason = silence.Author, silence.Reason
		}
		out = append(out, response)
	}
	writeJSON(w, http.StatusOK, map[string]any{"alerts": out})
	return nil
}

func (s *Server) handleAckAlert(w http.ResponseWriter, r *http.Request) error {
	fingerprint := r.PathValue("fingerprint")
	state, err := s.alerts.AlertState(r.Context(), fingerprint)
	if err != nil {
		return alertError(err)
	}
	if err := requireServiceInScope(r, state.Service); err != nil {
		return err
	}

	actor := principal(r)
	// The label is the account, not the id: an audit line and a chat message
	// both need something a human recognises.
	acknowledged, err := s.alerts.AcknowledgeAlert(r.Context(), fingerprint, actor.Label(), s.now())
	if err != nil {
		return alertError(err)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"fingerprint":     acknowledged.Fingerprint,
		"acknowledged_at": acknowledged.AcknowledgedAt,
		"acknowledged_by": acknowledged.AcknowledgedBy,
	})
	return nil
}

// handleAlertCause returns the RCA answer frozen when the alert fired, rather
// than recomputing it: the telemetry has moved on, and the reason it fired is
// what somebody reading this wants.
func (s *Server) handleAlertCause(w http.ResponseWriter, r *http.Request) error {
	fingerprint := r.PathValue("fingerprint")
	state, err := s.alerts.AlertState(r.Context(), fingerprint)
	if err != nil {
		return alertError(err)
	}
	if err := requireServiceInScope(r, state.Service); err != nil {
		return err
	}

	snapshot, err := s.alerts.AlertSnapshot(r.Context(), fingerprint)
	if err != nil {
		return alertError(err)
	}
	snapshot = snapshotWithin(snapshot, principal(r).AllowedServices())
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if len(snapshot) == 0 {
		snapshot = []byte("{}")
	}
	_, _ = w.Write(snapshot)
	return nil
}

// --- rules -------------------------------------------------------------------

func (s *Server) handleListRules(w http.ResponseWriter, r *http.Request) error {
	rules, err := s.alerts.Rules(r.Context())
	if err != nil {
		return err
	}

	allowed := principal(r).AllowedServices()
	// The application narrows the rules that name a service. It does not
	// touch the rules that name none: whether those are readable is a
	// question about the caller's team, answered by allowed alone.
	view, err := s.viewServices(r)
	if err != nil {
		return err
	}
	out := make([]ruleResponse, 0, len(rules))
	for _, rule := range rules {
		// A rule with no service watches everything, which only somebody who
		// can see everything may read.
		if rule.Service == "" && allowed != nil {
			continue
		}
		if !serviceVisible(view, rule.Service) {
			continue
		}
		out = append(out, toRuleResponse(rule))
	}
	writeJSON(w, http.StatusOK, map[string]any{"rules": out})
	return nil
}

func (s *Server) handleCreateRule(w http.ResponseWriter, r *http.Request) error {
	rule, err := s.decodeRule(w, r, 0)
	if err != nil {
		return err
	}
	saved, err := s.alerts.SaveRule(r.Context(), rule)
	if err != nil {
		return alertError(err)
	}
	writeJSON(w, http.StatusCreated, toRuleResponse(saved))
	return nil
}

func (s *Server) handleUpdateRule(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if err := s.requireRuleInScope(r, id); err != nil {
		return err
	}
	rule, err := s.decodeRule(w, r, id)
	if err != nil {
		return err
	}
	saved, err := s.alerts.SaveRule(r.Context(), rule)
	if err != nil {
		return alertError(err)
	}
	writeJSON(w, http.StatusOK, toRuleResponse(saved))
	return nil
}

// requireRuleInScope answers as missing a rule the caller may not see, which is
// what the list does with it. A rule naming no service watches every service,
// so only somebody who sees them all may change it.
func (s *Server) requireRuleInScope(r *http.Request, id int64) error {
	if principal(r).AllowedServices() == nil {
		return nil
	}
	rule, err := s.ruleByID(r, id)
	if err != nil {
		return err
	}
	if requireServiceInScope(r, rule.Service) != nil {
		return notFound("no such rule")
	}
	return nil
}

func (s *Server) ruleByID(r *http.Request, id int64) (alerting.Rule, error) {
	rules, err := s.alerts.Rules(r.Context())
	if err != nil {
		return alerting.Rule{}, err
	}
	i := slices.IndexFunc(rules, func(rule alerting.Rule) bool { return rule.ID == id })
	if i < 0 {
		return alerting.Rule{}, notFound("no such rule")
	}
	return rules[i], nil
}

// isAutomaticRule says whether rule id was provisioned by discovery. Discovery
// makes rules on and with no channel, so one switched off has to be able to
// come back on as it was made; only then is the channel check waived. A lookup
// failure keeps the check (the safe answer is "needs a channel").
func (s *Server) isAutomaticRule(r *http.Request, id int64) bool {
	if id == 0 {
		return false
	}
	rules, err := s.alerts.Rules(r.Context())
	if err != nil {
		return false
	}
	i := slices.IndexFunc(rules, func(rule alerting.Rule) bool { return rule.ID == id })
	return i >= 0 && rules[i].Origin == alerting.OriginAutomatic
}

// decodeRule validates a rule payload. The checks are here rather than in the
// store because the messages are what an operator reads while writing one, and
// a rule that cannot fire is worse than a rule that was refused.
func (s *Server) decodeRule(w http.ResponseWriter, r *http.Request, id int64) (alerting.Rule, error) {
	var req ruleRequest
	if err := decodeJSON(w, r, &req); err != nil {
		return alerting.Rule{}, err
	}
	if strings.TrimSpace(req.Name) == "" {
		return alerting.Rule{}, badRequest("a rule needs a name; it is what the notification is titled with")
	}

	kind, err := alerting.ParseKind(req.Kind)
	if err != nil {
		return alerting.Rule{}, badRequest("kind must be one of threshold, baseline_deviation, heartbeat, health, log_match, synthetic")
	}
	severity := alerting.SeverityWarning
	if req.Severity != "" {
		if severity, err = alerting.ParseSeverity(req.Severity); err != nil {
			return alerting.Rule{}, badRequest("severity must be info, warning or critical")
		}
	}
	if kind == alerting.KindHealth {
		if err := alerting.ValidateHealth(req.Definition); err != nil {
			return alerting.Rule{}, badRequest("%s", err.Error())
		}
		// A rule over every service fires for services a scoped caller was
		// never given, and its alerts would name them. Such a caller writes
		// rules about the services they have.
		if req.Service == "" && principal(r).AllowedServices() != nil {
			return alerting.Rule{}, badRequest("a health rule over every service needs access to every service; name one of yours")
		}
	} else if kind == alerting.KindSynthetic {
		if req.Definition.CheckID <= 0 {
			return alerting.Rule{}, badRequest("a synthetic rule watches a check, so it needs definition.check_id")
		}
		if req.Definition.Threshold < 0 || req.Definition.Threshold > 1 {
			return alerting.Rule{}, badRequest("definition.threshold is the lowest share of passing runs, between 0 and 1")
		}
		// The alert says how much of the check passes, so the check has to be
		// one the caller could have read that from.
		if principal(r).AllowedServices() != nil {
			if req.Service == "" {
				return alerting.Rule{}, badRequest("a synthetic rule over no service needs access to every service; name one of yours")
			}
			if _, err := s.visibleCheckByID(r, req.Definition.CheckID); err != nil {
				return alerting.Rule{}, err
			}
		}
	} else if kind == alerting.KindLogMatch {
		if err := validateLogRule(req.Definition); err != nil {
			return alerting.Rule{}, err
		}
		// The evaluator counts as the system, so a rule over every service
		// would count lines from services a scoped caller cannot see.
		if req.Service == "" && principal(r).AllowedServices() != nil {
			return alerting.Rule{}, badRequest("a log rule over every service needs access to every service; name one of yours")
		}
	} else if req.Service == "" && kind != alerting.KindThreshold {
		return alerting.Rule{}, badRequest("%s rules watch one service, so this rule needs one", kind)
	} else if req.Service == "" && principal(r).AllowedServices() != nil {
		return alerting.Rule{}, badRequest("a threshold over every service needs access to every service; name one of yours")
	}
	if err := requireServiceInScope(r, req.Service); req.Service != "" && err != nil {
		return alerting.Rule{}, err
	}
	if kind == alerting.KindThreshold || kind == alerting.KindBaselineDeviation {
		switch req.Definition.Metric {
		case alerting.MetricLatencyP99, alerting.MetricLatencyP50, alerting.MetricErrorRate, alerting.MetricRate:
		default:
			return alerting.Rule{}, badRequest("definition.metric must be latency_p99, latency_p50, error_rate or rate")
		}
	}
	// A disabled rule fires nothing, so it may have nowhere to fire: this is how
	// an automatic rule, provisioned with no channel, is switched off.
	if len(req.ChannelIDs) == 0 && (req.Enabled == nil || *req.Enabled) {
		// A policy may route it instead, but only one that exists now: a rule
		// saved with no channel and no policy fires into nothing.
		policies, err := s.alerts.Policies(r.Context())
		if err != nil {
			return alerting.Rule{}, err
		}
		if !slices.ContainsFunc(policies, func(p alerting.Policy) bool { return p.Enabled }) && !s.isAutomaticRule(r, id) {
			return alerting.Rule{}, badRequest("a rule with no channel fires into nothing; give it at least one, or create an alert policy")
		}
	}
	if req.ResolveAfterSeconds < 0 || req.RepeatEverySeconds < 0 {
		return alerting.Rule{}, badRequest("resolve_after_seconds and repeat_every_seconds cannot be negative")
	}

	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	return alerting.Rule{
		ID: id, Name: strings.TrimSpace(req.Name), Kind: kind, Service: req.Service,
		Environment: req.Environment, Operation: req.Operation, Severity: severity,
		Enabled: enabled, Definition: req.Definition,
		For:                  time.Duration(req.ForSeconds) * time.Second,
		EscalateAfter:        time.Duration(req.EscalateAfterSeconds) * time.Second,
		ResolveAfter:         time.Duration(req.ResolveAfterSeconds) * time.Second,
		RepeatEvery:          time.Duration(req.RepeatEverySeconds) * time.Second,
		ChannelIDs:           req.ChannelIDs,
		EscalationChannelIDs: req.EscalationChannelIDs,
	}, nil
}

// validateLogRule refuses a log rule that would match every line or count
// against a level the log store does not know.
func validateLogRule(d alerting.Definition) error {
	if strings.TrimSpace(d.Search) == "" && d.Level == "" && len(d.Attributes) == 0 {
		return badRequest("a log_match rule needs definition.search, definition.level or definition.attributes; otherwise it counts every line")
	}
	if _, ok := model.SeverityFromLevel(d.Level); d.Level != "" && !ok {
		return badRequest("definition.level: %q is not one of trace, debug, info, warn, error, fatal", d.Level)
	}
	if d.Threshold < 0 {
		return badRequest("definition.threshold is a count of lines and cannot be negative")
	}
	if d.Comparator != "" && d.Comparator != alerting.Above && d.Comparator != alerting.Below {
		return badRequest("definition.comparator must be > or <")
	}
	return nil
}

// --- policies ----------------------------------------------------------------

type policyRequest struct {
	Name         string              `json:"name"`
	Enabled      *bool               `json:"enabled"`
	Severities   []alerting.Severity `json:"severities"`
	Services     []string            `json:"services"`
	Environments []string            `json:"environments"`
	Kinds        []alerting.Kind     `json:"kinds"`
	ChannelIDs   []int64             `json:"channel_ids"`
}

func (s *Server) handleListPolicies(w http.ResponseWriter, r *http.Request) error {
	policies, err := s.alerts.Policies(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"policies": policies})
	return nil
}

// requirePolicyScope: a policy routes alerts from every service, including ones
// a scoped caller cannot see, so changing one is for an unscoped caller only.
func requirePolicyScope(r *http.Request) error {
	if principal(r).AllowedServices() != nil {
		return &httpError{status: http.StatusForbidden, code: codeForbidden,
			message: "alert policies route every service's alerts; they need access to every service"}
	}
	return nil
}

// handleSavePolicy creates (POST) or replaces (PUT) one policy.
func (s *Server) handleSavePolicy(w http.ResponseWriter, r *http.Request) error {
	var id int64
	if r.Method == http.MethodPut {
		var err error
		if id, err = pathID(r, "id"); err != nil {
			return err
		}
	}
	if err := requirePolicyScope(r); err != nil {
		return err
	}
	var req policyRequest
	if err := decodeJSON(w, r, &req); err != nil {
		return err
	}
	if strings.TrimSpace(req.Name) == "" {
		return badRequest("a policy needs a name")
	}
	if len(req.ChannelIDs) == 0 {
		return badRequest("a policy with no channel routes nothing; give it at least one")
	}
	for _, severity := range req.Severities {
		if _, err := alerting.ParseSeverity(string(severity)); err != nil {
			return badRequest("severities: %q is not info, warning or critical", severity)
		}
	}
	for _, kind := range req.Kinds {
		if _, err := alerting.ParseKind(string(kind)); err != nil {
			return badRequest("kinds: %q is not a rule kind", kind)
		}
	}
	for _, pattern := range req.Services {
		if _, err := path.Match(pattern, ""); err != nil {
			return badRequest("services: %q is not a valid pattern", pattern)
		}
	}
	enabled := req.Enabled == nil || *req.Enabled
	saved, err := s.alerts.SavePolicy(r.Context(), alerting.Policy{
		ID: id, Name: strings.TrimSpace(req.Name), Enabled: enabled,
		Severities: req.Severities, Services: req.Services, Environments: req.Environments,
		Kinds: req.Kinds, ChannelIDs: req.ChannelIDs,
	})
	if err != nil {
		return alertError(err)
	}
	status := http.StatusOK
	if id == 0 {
		status = http.StatusCreated
	}
	writeJSON(w, status, saved)
	return nil
}

func (s *Server) handleDeletePolicy(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if err := requirePolicyScope(r); err != nil {
		return err
	}
	if err := s.alerts.DeletePolicy(r.Context(), id); err != nil {
		return alertError(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) handleDeleteRule(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if err := s.requireRuleInScope(r, id); err != nil {
		return err
	}
	if err := s.alerts.DeleteRule(r.Context(), id); err != nil {
		return alertError(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// --- silences ----------------------------------------------------------------

// silenceService is the one service a silence can reach, or "" when it reaches
// every service. A silence by rule alone reaches what the rule watches.
func (s *Server) silenceService(r *http.Request, silence alerting.Silence) (string, error) {
	if silence.Service != "" || silence.RuleID == 0 {
		return silence.Service, nil
	}
	rule, err := s.ruleByID(r, silence.RuleID)
	return rule.Service, err
}

func (s *Server) handleListSilences(w http.ResponseWriter, r *http.Request) error {
	silences, err := s.alerts.Silences(r.Context())
	if err != nil {
		return err
	}
	if principal(r).AllowedServices() != nil {
		// One over every service is listed: it keeps the caller's own alerts
		// quiet too, and they are owed the reason.
		var visible []alerting.Silence
		for _, silence := range silences {
			service, err := s.silenceService(r, silence)
			if err == nil && (service == "" || requireServiceInScope(r, service) == nil) {
				visible = append(visible, silence)
			}
		}
		silences = visible
	}
	// Only what can still silence something: the page counts this list as
	// "in force", and an ended silence is history the audit log keeps.
	now := s.now()
	live := make([]alerting.Silence, 0, len(silences))
	for _, silence := range silences {
		if silence.EndsAt.IsZero() || now.Before(silence.EndsAt) {
			live = append(live, silence)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"silences": live})
	return nil
}

func (s *Server) handleCreateSilence(w http.ResponseWriter, r *http.Request) error {
	var req silenceRequest
	if err := decodeJSON(w, r, &req); err != nil {
		return err
	}
	if strings.TrimSpace(req.Reason) == "" {
		return badRequest("a silence needs a reason; one without it is how an outage goes unnoticed")
	}

	now := s.now()
	silence := alerting.Silence{
		Reason: strings.TrimSpace(req.Reason), Author: principal(r).Label(),
		Service: req.Service, Environment: req.Environment, Operation: req.Operation,
		RuleID: req.RuleID, StartsAt: now, Recurrence: alerting.RecurrenceNone,
		DailyStart: req.DailyStart, DailyEnd: req.DailyEnd, Maintenance: req.Maintenance,
	}
	if req.Severity != "" {
		severity, err := alerting.ParseSeverity(req.Severity)
		if err != nil {
			return badRequest("severity must be info, warning or critical")
		}
		silence.Severity = severity
	}
	if req.StartsAt != nil {
		silence.StartsAt = *req.StartsAt
	}
	switch {
	case req.EndsAt != nil:
		silence.EndsAt = *req.EndsAt
	case req.Minutes > 0:
		silence.EndsAt = silence.StartsAt.Add(time.Duration(req.Minutes) * time.Minute)
	default:
		return badRequest("a silence needs an end: give minutes or ends_at")
	}
	if !silence.EndsAt.After(silence.StartsAt) {
		return badRequest("a silence must end after it starts")
	}
	if req.Recurrence == string(alerting.RecurrenceWeekly) {
		silence.Recurrence = alerting.RecurrenceWeekly
		for _, day := range req.Weekdays {
			if day < 0 || day > 6 {
				return badRequest("weekdays run 0 (Sunday) to 6 (Saturday)")
			}
			silence.Weekdays = append(silence.Weekdays, time.Weekday(day))
		}
		if silence.DailyStart == "" || silence.DailyEnd == "" {
			return badRequest("a weekly window needs daily_start and daily_end, such as 02:00 and 03:30")
		}
		if req.TimeZone != "" {
			if len(req.TimeZone) > 64 || req.TimeZone == "Local" {
				return badRequest("time_zone must be an IANA zone such as Asia/Tashkent")
			}
			if _, err := time.LoadLocation(req.TimeZone); err != nil {
				return badRequest("time_zone must be an IANA zone such as Asia/Tashkent")
			}
			silence.TimeZone = req.TimeZone
		}
	}

	// Quiet about a service is a change to that service, and in maintenance its
	// incidents do not open at all.
	if principal(r).AllowedServices() != nil {
		service, err := s.silenceService(r, silence)
		if err != nil {
			return err
		}
		if service == "" {
			return badRequest("a silence over every service needs access to every service; name one of yours")
		}
		if err := requireServiceInScope(r, service); err != nil {
			return err
		}
	}

	created, err := s.alerts.CreateSilence(r.Context(), silence, principal(r).UserID)
	if err != nil {
		return alertError(err)
	}
	writeJSON(w, http.StatusCreated, created)
	return nil
}

// requireSilenceInScope keeps a scoped caller to the silences of their own
// services. One over every service they can read in the list, so it is refused
// by name rather than answered as missing.
func (s *Server) requireSilenceInScope(r *http.Request, id int64) error {
	if principal(r).AllowedServices() == nil {
		return nil
	}
	silences, err := s.alerts.Silences(r.Context())
	if err != nil {
		return err
	}
	i := slices.IndexFunc(silences, func(silence alerting.Silence) bool { return silence.ID == id })
	if i < 0 {
		return notFound("no such silence")
	}
	service, err := s.silenceService(r, silences[i])
	if err != nil {
		return err
	}
	if service == "" {
		return &httpError{status: http.StatusForbidden, code: codeForbidden,
			message: "this silence covers every service; lifting it needs access to every service"}
	}
	if requireServiceInScope(r, service) != nil {
		return notFound("no such silence")
	}
	return nil
}

func (s *Server) handleDeleteSilence(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if err := s.requireSilenceInScope(r, id); err != nil {
		return err
	}
	if err := s.alerts.DeleteSilence(r.Context(), id); err != nil {
		return alertError(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// --- channels ----------------------------------------------------------------

func (s *Server) handleListChannels(w http.ResponseWriter, r *http.Request) error {
	channels, err := s.alerts.Channels(r.Context())
	if err != nil {
		return err
	}

	out := make([]map[string]any, 0, len(channels))
	for _, channel := range channels {
		out = append(out, channelBody(channel))
	}
	writeJSON(w, http.StatusOK, map[string]any{"channels": out})
	return nil
}

// channelBody renders a channel with its secrets replaced. There is no endpoint
// that returns a bot token or an SMTP password, in any shape: a credential that
// can be read back is one that leaks through a screen share.
func channelBody(channel notify.Channel) map[string]any {
	redacted := channel.Redacted()
	return map[string]any{
		"id": redacted.ID, "name": redacted.Name, "kind": redacted.Kind,
		"enabled": redacted.Enabled, "created_at": redacted.CreatedAt, "config": redacted.Config,
	}
}

func (s *Server) handleCreateChannel(w http.ResponseWriter, r *http.Request) error {
	channel, err := s.decodeChannel(w, r, 0)
	if err != nil {
		return err
	}
	if err := channel.Check(); err != nil {
		return badRequest("%s", err.Error())
	}
	saved, err := s.alerts.SaveChannel(r.Context(), channel)
	if err != nil {
		return alertError(err)
	}
	writeJSON(w, http.StatusCreated, channelBody(saved))
	return nil
}

// handleUpdateChannel keeps a secret the caller did not resend.
//
// The console renders redacted values, so a form submitted unchanged would
// otherwise store "•••••" as the bot token — which is the classic way an edit
// screen destroys the credential it was showing.
func (s *Server) handleUpdateChannel(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	existing, err := s.alerts.Channel(r.Context(), id)
	if err != nil {
		return alertError(err)
	}
	channel, err := s.decodeChannel(w, r, id)
	if err != nil {
		return err
	}

	if err := channel.Keep(existing); err != nil {
		return badRequest("%s", err.Error())
	}
	if err := channel.Check(); err != nil {
		return badRequest("%s", err.Error())
	}

	saved, err := s.alerts.SaveChannel(r.Context(), channel)
	if err != nil {
		return alertError(err)
	}
	writeJSON(w, http.StatusOK, channelBody(saved))
	return nil
}

func (s *Server) decodeChannel(w http.ResponseWriter, r *http.Request, id int64) (notify.Channel, error) {
	var req channelRequest
	if err := decodeJSON(w, r, &req); err != nil {
		return notify.Channel{}, err
	}
	if strings.TrimSpace(req.Name) == "" {
		return notify.Channel{}, badRequest("a channel needs a name")
	}
	switch req.Kind {
	case notify.KindTelegram, notify.KindWebhook, notify.KindSlack, notify.KindEmail,
		notify.KindPagerDuty, notify.KindOpsgenie:
	default:
		return notify.Channel{}, badRequest("kind must be telegram, webhook, slack, email, pagerduty or opsgenie")
	}

	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	config := req.Config
	if config == nil {
		config = map[string]any{}
	}
	return notify.Channel{
		ID: id, Name: strings.TrimSpace(req.Name), Kind: req.Kind,
		Config: config, Enabled: enabled,
	}, nil
}

func (s *Server) handleDeleteChannel(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if err := s.alerts.DeleteChannel(r.Context(), id); err != nil {
		return alertError(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// handleTestChannel sends a message now.
//
// It exists because a channel that has never been tested is a channel that
// fails during the first outage, and the failure is then indistinguishable from
// there being nothing to say.
func (s *Server) handleTestChannel(w http.ResponseWriter, r *http.Request) error {
	if s.notifier == nil {
		return &httpError{status: http.StatusServiceUnavailable, code: codeUnavailable,
			message: "this process cannot send notifications"}
	}
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	channel, err := s.alerts.Channel(r.Context(), id)
	if err != nil {
		return alertError(err)
	}

	// In the language alerts will use, so the test also shows what they
	// will read like.
	lang := s.notificationLanguage(r.Context())
	message := notify.Message{
		Title:    i18n.Text(lang, "notify.test.title"),
		Body:     i18n.Text(lang, "notify.test.body", "who", principal(r).Label()),
		Severity: string(alerting.SeverityInfo),
		URL:      s.consoleLink(r.Context()),
	}
	// Enabled for the duration of the test: somebody testing a channel they
	// have not switched on yet is checking it works before relying on it.
	channel.Enabled = true
	if err := s.notifier.Dispatch(r.Context(), []notify.Channel{channel}, message, "test", ""); err != nil {
		return &httpError{status: http.StatusBadGateway, code: codeUnavailable,
			message: "the channel refused the test: " + err.Error()}
	}
	writeJSON(w, http.StatusOK, map[string]any{"sent": true})
	return nil
}

// handleTestPreview is the test message as it would be written in a
// language, without sending it: the channels page shows it beside the
// notification-language choice, so the choice is made by reading.
func (s *Server) handleTestPreview(w http.ResponseWriter, r *http.Request) error {
	lang := s.notificationLanguage(r.Context())
	if raw := r.URL.Query().Get("lang"); raw != "" {
		parsed, ok := i18n.Parse(raw)
		if !ok {
			return badRequest("lang must be one of en, uz, ru")
		}
		lang = parsed
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"lang":  string(lang),
		"title": i18n.Text(lang, "notify.test.title"),
		"body":  i18n.Text(lang, "notify.test.body", "who", principal(r).Label()),
	})
	return nil
}

func (s *Server) handleListDeliveries(w http.ResponseWriter, r *http.Request) error {
	limit := 0
	if raw := r.URL.Query().Get("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 {
			return badRequest("limit must be a positive number")
		}
		limit = parsed
	}
	deliveries, err := s.alerts.Deliveries(r.Context(), limit)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"deliveries": deliveries})
	return nil
}

// --- helpers -----------------------------------------------------------------

// consoleLink is the address notifications point back at. It is read from the
// settings rather than held in a field, so changing it takes effect on the next
// message instead of on the next restart.
func (s *Server) consoleLink(ctx context.Context) string {
	if s.settings == nil {
		return ""
	}
	settings, err := s.settings.Settings(ctx)
	if err != nil {
		return ""
	}
	return settings.ConsoleURL
}

// notificationLanguage is the instance's language for channels, English
// when the settings cannot be read.
func (s *Server) notificationLanguage(ctx context.Context) i18n.Locale {
	if s.settings == nil {
		return i18n.EN
	}
	settings, err := s.settings.Settings(ctx)
	if err != nil {
		return i18n.EN
	}
	if l, ok := i18n.Parse(settings.NotificationLanguage); ok {
		return l
	}
	return i18n.EN
}

func serviceVisible(allowed []string, service string) bool {
	if allowed == nil || service == "" {
		return true
	}
	for _, name := range allowed {
		if name == service {
			return true
		}
	}
	return false
}

func alertError(err error) error {
	switch {
	case errors.Is(err, model.ErrNotFound):
		return notFound("no such alert, rule, silence, channel or policy")
	case errors.Is(err, model.ErrInvalid):
		return badRequest("%s", err.Error())
	case errors.Is(err, model.ErrConflict):
		return &httpError{status: http.StatusConflict, code: "conflict",
			message: "something with that name already exists"}
	default:
		return err
	}
}
