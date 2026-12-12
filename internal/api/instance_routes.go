package api

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/i18n"
	"github.com/helios-io/helios/internal/model"
)

// Instance settings and the service registry: the two screens that describe
// the installation rather than the telemetry in it.

func (s *Server) instanceRoutes(mux *http.ServeMux) {
	if s.settings != nil {
		s.route(mux, http.MethodGet, "/api/v1/admin/settings", auth.PermSettingsRead, s.handleGetSettings)
		s.route(mux, http.MethodPut, "/api/v1/admin/settings", auth.PermSettingsWrite, s.handlePutSettings)
	}
	if s.registry != nil {
		s.route(mux, http.MethodGet, "/api/v1/registry", auth.PermServicesRead, s.handleRegistry)
		s.route(mux, http.MethodPut, "/api/v1/registry/{name}", auth.PermServicesWrite, s.handlePutRegistryEntry)
		// DELETE retires; it does not delete. The name is the HTTP one for
		// "take this out of the collection", which is exactly what it does —
		// the collection being the list of services this instance watches.
		s.route(mux, http.MethodDelete, "/api/v1/registry/{name}", auth.PermServicesWrite, s.handleRetireRegistryEntry)
		s.route(mux, http.MethodPost, "/api/v1/registry/{name}/restore", auth.PermServicesWrite, s.handleRestoreRegistryEntry)
		if s.purge != nil {
			s.route(mux, http.MethodPost, "/api/v1/registry/{name}/purge", auth.PermServicesPurge, s.handlePurgeService)
		}
	}
}

// retentionBounds are the limits a settings write is held to. The floor is a
// day because a TTL of zero deletes the instance's history at the next merge;
// the ceiling is ten years because a number that large is a typo.
const (
	minRetentionDays = 1
	maxRetentionDays = 3650
)

type settingsResponse struct {
	Settings model.InstanceSettings `json:"settings"`
	// AppliedTo names the storage tables whose TTL was rewritten, so the
	// answer to "did that do anything" is in the response rather than in the
	// operator's trust.
	AppliedTo []string `json:"applied_to,omitempty"`
	// Defaults is what an unconfigured instance would hold, so the console can
	// mark a changed value and offer it back without a copy that drifts.
	Defaults *model.InstanceSettings `json:"defaults,omitempty"`
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) error {
	settings, err := s.settings.Settings(r.Context())
	if err != nil {
		return err
	}
	defaults := model.DefaultSettings()
	writeJSON(w, http.StatusOK, settingsResponse{Settings: settings, Defaults: &defaults})
	return nil
}

// handlePutSettings replaces the settings and pushes retention into storage.
//
// The write is a full replace rather than a patch because the console edits a
// form it loaded a moment earlier, and a partial update of a document with
// nested fields is where two editors quietly overwrite each other.
func (s *Server) handlePutSettings(w http.ResponseWriter, r *http.Request) error {
	var req model.InstanceSettings
	if err := decodeJSON(w, r, &req); err != nil {
		return err
	}

	current, err := s.settings.Settings(r.Context())
	if err != nil {
		return err
	}
	if strings.TrimSpace(req.InstanceName) == "" {
		return badRequest("the instance needs a name; it is what the console and every alert are labelled with")
	}
	if err := validateEndpoint("otlp_http_endpoint", req.OTLPHTTPEndpoint, true); err != nil {
		return err
	}
	if err := validateEndpoint("otlp_grpc_endpoint", req.OTLPGRPCEndpoint, false); err != nil {
		return err
	}
	if err := validateEndpoint("console_url", req.ConsoleURL, true); err != nil {
		return err
	}
	if req.DefaultEnvironment == "" {
		req.DefaultEnvironment = current.DefaultEnvironment
	}
	// Empty is a console older than the setting: keep what is stored.
	if req.NotificationLanguage == "" {
		req.NotificationLanguage = current.NotificationLanguage
	}
	if _, ok := i18n.Parse(req.NotificationLanguage); !ok {
		return badRequest("notification_language must be one of en, uz, ru")
	}
	for label, days := range map[string]int{
		"retention.raw_days":    req.Retention.RawDays,
		"retention.rollup_days": req.Retention.RollupDays,
	} {
		if days < minRetentionDays || days > maxRetentionDays {
			return badRequest("%s must be between %d and %d days", label, minRetentionDays, maxRetentionDays)
		}
	}
	// A pillar override of zero is "use the instance default", so zero is
	// allowed here where it is refused above. Anything else is held to the same
	// bounds: an override is still a TTL.
	for _, pillar := range model.Pillars() {
		tier := req.Retention.Override(pillar)
		for label, days := range map[string]int{
			"hot_days":        tier.HotDays,
			"aggregated_days": tier.AggregatedDays,
		} {
			if days != 0 && (days < minRetentionDays || days > maxRetentionDays) {
				return badRequest("retention.pillars.%s.%s must be 0 or between %d and %d days",
					pillar, label, minRetentionDays, maxRetentionDays)
			}
		}
	}

	if req.DataCollectors, err = model.NormalizeDataCollectors(req.DataCollectors); err != nil {
		return badRequest("data_collectors: %s", err)
	}

	saved, err := s.settings.SaveSettings(r.Context(), req, principal(r).UserID)
	if err != nil {
		return err
	}

	resp := settingsResponse{Settings: saved}
	// Applied only when it changed: an ALTER on every save would rewrite the
	// TTL of every table each time somebody renamed the instance.
	if s.retention != nil && saved.Retention != current.Retention {
		if err := s.retention.ApplyRetention(r.Context(), saved.Retention); err != nil {
			// The row is saved and storage disagrees with it. Saying so is the
			// only honest answer: reporting success would leave an operator
			// believing a retention that is not in force.
			s.logger.Error("retention could not be applied to storage", "error", err)
			return &httpError{status: http.StatusBadGateway, code: codeUnavailable,
				message: "settings were saved, but storage refused the new retention: " + err.Error()}
		}
		resp.AppliedTo = s.retention.RetentionTables()
	}
	writeJSON(w, http.StatusOK, resp)
	return nil
}

// validateEndpoint refuses the two shapes that produce a snippet nobody can
// use: a URL that is not one, and a host:port with a scheme glued onto it.
func validateEndpoint(field, value string, wantScheme bool) error {
	if strings.TrimSpace(value) == "" {
		return nil // optional: an instance that has not published one yet
	}
	if wantScheme {
		parsed, err := url.Parse(value)
		if err != nil || parsed.Scheme == "" || parsed.Host == "" {
			return badRequest("%s must be a full URL, such as https://helios.example.com:4318", field)
		}
		return nil
	}
	if strings.Contains(value, "://") {
		return badRequest("%s is a host and port, such as helios.example.com:4317, with no scheme", field)
	}
	return nil
}

// --- registry ----------------------------------------------------------------

func (s *Server) handleRegistry(w http.ResponseWriter, r *http.Request) error {
	entries, err := s.registry.Registry(r.Context(), r.URL.Query().Get("env"))
	if err != nil {
		return err
	}

	// Retired services are left out unless they are asked for. The default is
	// what every other screen wants — the services this instance watches — and
	// the flag is for the one screen that manages retirement and therefore has
	// to see what it has retired.
	if r.URL.Query().Get("include_retired") == "" {
		live := make([]model.ServiceRegistryEntry, 0, len(entries))
		for _, entry := range entries {
			if entry.RetiredAt == nil {
				live = append(live, entry)
			}
		}
		entries = live
	}

	// Scoped like every other read: a user in teams mode sees registry rows
	// for the services they may see and learns nothing about the others.
	allowed := principal(r).AllowedServices()
	if allowed != nil {
		permitted := make(map[string]struct{}, len(allowed))
		for _, name := range allowed {
			permitted[name] = struct{}{}
		}
		scoped := make([]model.ServiceRegistryEntry, 0, len(entries))
		for _, entry := range entries {
			if _, ok := permitted[entry.Service]; ok {
				scoped = append(scoped, entry)
			}
		}
		entries = scoped
	}

	writeJSON(w, http.StatusOK, map[string]any{"services": entries})
	return nil
}

type registryPatchRequest struct {
	Environment   string  `json:"environment"`
	DisplayName   *string `json:"display_name"`
	Team          *string `json:"team"`
	Tier          *int    `json:"tier"`
	RepositoryURL *string `json:"repository_url"`
	RunbookURL    *string `json:"runbook_url"`
	Application   *string `json:"application"`
}

func (s *Server) handlePutRegistryEntry(w http.ResponseWriter, r *http.Request) error {
	name := r.PathValue("name")
	if err := requireServiceInScope(r, name); err != nil {
		return err
	}

	var req registryPatchRequest
	if err := decodeJSON(w, r, &req); err != nil {
		return err
	}

	entry, err := s.registry.UpdateRegistryEntry(r.Context(), name, req.Environment, model.RegistryPatch{
		DisplayName: req.DisplayName, Team: req.Team, Tier: req.Tier,
		RepositoryURL: req.RepositoryURL, RunbookURL: req.RunbookURL, Application: req.Application,
	})
	if err != nil {
		if errors.Is(err, model.ErrInvalid) {
			return badRequest("%s", err.Error())
		}
		return err
	}
	writeJSON(w, http.StatusOK, entry)
	return nil
}

// --- the service lifecycle ----------------------------------------------------
//
// Three endpoints for two decisions. Retire and restore are the same decision
// in both directions and share a permission; purge is a different one and does
// not.

func (s *Server) handleRetireRegistryEntry(w http.ResponseWriter, r *http.Request) error {
	return s.setRetired(w, r, true)
}

func (s *Server) handleRestoreRegistryEntry(w http.ResponseWriter, r *http.Request) error {
	return s.setRetired(w, r, false)
}

func (s *Server) setRetired(w http.ResponseWriter, r *http.Request, retired bool) error {
	name := r.PathValue("name")
	if err := requireServiceInScope(r, name); err != nil {
		return err
	}

	entry, err := s.registry.SetRegistryRetired(r.Context(), name, r.URL.Query().Get("env"), retired)
	switch {
	case errors.Is(err, model.ErrNotFound):
		// Deliberately not an upsert: retiring a name nobody has seen would
		// create the row it claims to be removing.
		return notFound("no service named %q is in the registry", name)
	case errors.Is(err, model.ErrInvalid):
		return badRequest("%s", err.Error())
	case err != nil:
		return err
	}

	writeJSON(w, http.StatusOK, entry)
	return nil
}

type purgeRequest struct {
	Environment string `json:"environment"`
	// Confirm must repeat the service name. A purge is reached from a table of
	// services that all look alike, and the row under the pointer is not always
	// the row in the operator's head.
	Confirm string `json:"confirm"`
}

type purgeResponse struct {
	Service     string `json:"service"`
	Environment string `json:"environment"`
	// Purged names the tables a delete was issued against. The deletes are
	// ClickHouse mutations, which run in the background, so this is what was
	// asked rather than what is already gone — the same distinction the
	// retention response draws.
	Purged  []string `json:"purged"`
	Pending bool     `json:"pending"`
	// service itself and has now taken back. Rules a person wrote are not
	// counted here because they are not touched.
	RemovedRules int `json:"removed_rules"`
}

// handlePurgeService deletes a retired service's telemetry and then its row.
//
// The order matters. Telemetry first, because a failed mutation leaves a row
// that still says what is being deleted and can be retried; the row last,
// because deleting it first would leave data nothing in the console names.
func (s *Server) handlePurgeService(w http.ResponseWriter, r *http.Request) error {
	name := r.PathValue("name")
	if err := requireServiceInScope(r, name); err != nil {
		return err
	}

	var req purgeRequest
	if err := decodeJSON(w, r, &req); err != nil {
		return err
	}
	if req.Confirm != name {
		return badRequest("to purge %q, confirm has to repeat it exactly", name)
	}

	entry, err := s.registry.RegistryEntry(r.Context(), name, req.Environment)
	switch {
	case errors.Is(err, model.ErrNotFound):
		return notFound("no service named %q is in the registry", name)
	case err != nil:
		return err
	}
	if entry.RetiredAt == nil {
		// The interlock. Nothing is deleted by the same click that decided to
		// delete it: a service has to have been retired, and seen to be retired,
		// first.
		return conflict("%q has to be retired before it can be purged", name)
	}

	purged, err := s.purge.PurgeService(r.Context(), entry.Service, entry.Environment)
	if err != nil {
		return err
	}
	if err := s.registry.DeleteRegistryEntry(r.Context(), entry.Service, entry.Environment); err != nil &&
		!errors.Is(err, model.ErrNotFound) {
		return err
	}

	// Last, and not fatal. The telemetry is already gone and the row with it;
	// a failure here leaves rules watching a name that will never report,
	// which is untidy rather than wrong, and it is logged rather than turned
	// into a 500 for a purge that succeeded.
	var rules int
	if s.provisioned != nil {
		var err error
		if rules, err = s.provisioned.DeleteAutomatic(r.Context(), entry.Service, entry.Environment); err != nil {
			s.logger.Error("the automatic rules of a purged service could not be removed",
				"service", entry.Service, "environment", entry.Environment, "error", err)
		}
	}

	writeJSON(w, http.StatusOK, purgeResponse{
		Service:      entry.Service,
		Environment:  entry.Environment,
		Purged:       purged,
		Pending:      true,
		RemovedRules: rules,
	})
	return nil
}
