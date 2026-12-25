package api

import (
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/sirius-io/sirius/internal/auth"
	"github.com/sirius-io/sirius/internal/ingest"
	"github.com/sirius-io/sirius/internal/model"
	"github.com/sirius-io/sirius/internal/setup"
)

// Quick setup. Three endpoints: what can be connected, the instructions for
// one of them, and whether it worked.

func (s *Server) setupRoutes(mux *http.ServeMux) {
	s.route(mux, http.MethodGet, "/api/v1/setup/targets", auth.PermServicesRead, s.handleSetupTargets)
	s.route(mux, http.MethodPost, "/api/v1/setup/snippet", auth.PermServicesRead, s.handleSetupSnippet)
	s.route(mux, http.MethodGet, "/api/v1/setup/status", auth.PermServicesRead, s.handleSetupStatus)

	// Minting a key is a key operation, so it carries the key permission
	// rather than the setup one: the wizard must not be a way around the
	// permission that guards /admin/api-keys.
	if s.auth != nil && s.directory != nil {
		s.route(mux, http.MethodPost, "/api/v1/setup/keys", auth.PermAPIKeysWrite, s.handleSetupKey)
	}
}

// statusWindow is how far back the status endpoint looks for telemetry. A
// wizard is used in the minutes after a key is issued, and a wider window
// would report a service that was connected last week as connected now.
const statusWindow = 30 * time.Minute

func (s *Server) handleSetupTargets(w http.ResponseWriter, r *http.Request) error {
	writeJSON(w, http.StatusOK, map[string]any{"targets": setup.Targets()})
	return nil
}

type setupSnippetRequest struct {
	Target      string `json:"target"`
	Service     string `json:"service"`
	Environment string `json:"environment"`
	// APIKey is optional. It travels in a POST body rather than a query string
	// because a key in a URL is a key in an access log, a browser history and
	// a referrer header.
	APIKey string `json:"api_key"`
}

func (s *Server) handleSetupSnippet(w http.ResponseWriter, r *http.Request) error {
	var req setupSnippetRequest
	if err := decodeJSON(w, r, &req); err != nil {
		return err
	}

	params, err := s.setupParams(r, req.Service, req.Environment)
	if err != nil {
		return err
	}
	params.APIKey = req.APIKey

	instructions, err := setup.Render(req.Target, params)
	if err != nil {
		return badRequest("%s", err.Error())
	}
	writeJSON(w, http.StatusOK, instructions)
	return nil
}

type setupKeyRequest struct {
	Service     string `json:"service"`
	Environment string `json:"environment"`
	// Target is optional: with it, the response carries the rendered
	// instructions as well, so connecting a service is one request rather than
	// two and the key never has to travel back up to be substituted.
	Target string `json:"target"`
}

// handleSetupKey mints an ingest key for one service.
//
// The scope is ingest and nothing else, whatever the actor holds: a credential
// that is about to be pasted into a deployment manifest should be able to write
// telemetry and read nothing at all.
func (s *Server) handleSetupKey(w http.ResponseWriter, r *http.Request) error {
	var req setupKeyRequest
	if err := decodeJSON(w, r, &req); err != nil {
		return err
	}
	service := strings.TrimSpace(req.Service)
	if service == "" {
		return badRequest("a key needs the service it is for; it is what the console shows it against")
	}

	key, plain, err := s.auth.IssueAPIKey(r.Context(), principal(r), auth.NewAPIKeyRequest{
		Name:    "quick setup: " + service,
		Scopes:  []auth.Scope{auth.ScopeIngest},
		Service: service,
	})
	if err != nil {
		return adminError(err)
	}

	params, err := s.setupParams(r, service, req.Environment)
	if err != nil {
		return err
	}
	params.APIKey = plain

	body := map[string]any{
		"api_key":             toAPIKeyResponse(key),
		"key_shown_once":      plain,
		"key_shown_once_note": "this is the only time the key is shown; the snippet below already carries it",
		"key_prefix":          key.KeyPrefix,
	}
	if req.Target != "" {
		instructions, err := setup.Render(req.Target, params)
		if err != nil {
			return badRequest("%s", err.Error())
		}
		body["instructions"] = instructions
	}

	// The registry row is created now rather than when telemetry arrives, so
	// the service is in the list while somebody is still deploying it and the
	// wizard has something to show.
	if s.registry != nil {
		if _, err := s.registry.UpdateRegistryEntry(r.Context(), service, req.Environment, model.RegistryPatch{}); err != nil {
			s.logger.Warn("could not pre-register the service", "service", service, "error", err)
		}
	}

	writeJSON(w, http.StatusCreated, body)
	return nil
}

// handleSetupStatus is the live panel.
//
// It gathers three pieces of evidence — what the span store holds, what the
// registry remembers, and what the collector counted — and hands them to
// setup.Diagnose, which is where the actual reasoning lives so it can be tested
// without a database.
func (s *Server) handleSetupStatus(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	service := strings.TrimSpace(q.Get("service"))
	if service == "" {
		return badRequest("service is required")
	}
	if err := requireServiceInScope(r, service); err != nil {
		return err
	}

	evidence := setup.Evidence{Service: service}

	now := s.now()
	summaries, err := s.store.Services(r.Context(), model.ServiceFilter{
		Range:           model.TimeRange{From: now.Add(-statusWindow), To: now},
		Environment:     q.Get("env"),
		AllowedServices: principal(r).AllowedServices(),
	})
	if err != nil {
		// The span store being unreachable is not the reader's problem to
		// diagnose, and the counters below can still explain a rejection.
		s.logger.Warn("setup status could not read the span store", "error", err)
	}
	for _, summary := range summaries {
		if summary.Name != service {
			continue
		}
		evidence.Spans = int64(summary.Calls)
		lastSeen := summary.LastSeen
		evidence.LastSeenAt = &lastSeen
	}

	if s.registry != nil {
		if entry, err := s.registry.RegistryEntry(r.Context(), service, q.Get("env")); err == nil {
			firstSeen := entry.FirstSeenAt
			evidence.FirstSeenAt = &firstSeen
		}
	}

	if s.ingestEvents != nil {
		keyPrefix := q.Get("key_prefix")
		filter := ingest.SummaryFilter{
			KeyPrefix: keyPrefix,
			Since:     now.Add(-statusWindow),
		}
		counters, err := s.ingestEvents.IngestSummary(r.Context(), filter)
		if err != nil {
			s.logger.Warn("setup status could not read ingest counters", "error", err)
		}
		// What else the key has been sending is another team's, as often as not.
		if allowed := principal(r).AllowedServices(); allowed != nil {
			counters = slices.DeleteFunc(counters, func(c ingest.Summary) bool {
				return c.Service != "" && !slices.Contains(allowed, c.Service)
			})
		}
		evidence.Summaries = counters
		// Without a prefix the filter matches every key, and Diagnose has to
		// know that: a rejection in an unscoped set belongs to whichever key
		// produced it, not to the one being onboarded. The console sends a
		// prefix only when its own wizard minted the key, so the ordinary
		// paste-an-existing-key path arrives here with none.
		evidence.AllKeys = keyPrefix == ""
	}

	writeJSON(w, http.StatusOK, setup.Diagnose(evidence))
	return nil
}

// setupParams fills in the instance half of a snippet: the endpoints an agent
// should send to, and the environment a service defaults into.
func (s *Server) setupParams(r *http.Request, service, environment string) (setup.Params, error) {
	params := setup.Params{Service: service, Environment: environment}
	if s.settings == nil {
		return params, nil
	}

	settings, err := s.settings.Settings(r.Context())
	if err != nil {
		return setup.Params{}, err
	}
	params.Endpoint = settings.OTLPHTTPEndpoint
	params.GRPCEndpoint = settings.OTLPGRPCEndpoint
	if params.Environment == "" {
		params.Environment = settings.DefaultEnvironment
	}
	return params, nil
}
