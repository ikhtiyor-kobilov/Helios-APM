// Package api serves the SIRIUS read API over HTTP.
//
// Transport is REST and JSON. The console is the only consumer, and a
// developer being able to curl an endpoint during an incident is worth more
// than the bytes a binary protocol would save.
package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/sirius-io/sirius/internal/alerting"
	"github.com/sirius-io/sirius/internal/auth"
	"github.com/sirius-io/sirius/internal/incident"
	"github.com/sirius-io/sirius/internal/ingest"
	"github.com/sirius-io/sirius/internal/investigate"
	"github.com/sirius-io/sirius/internal/model"
	"github.com/sirius-io/sirius/internal/notify"
	"github.com/sirius-io/sirius/internal/playbook"
	"github.com/sirius-io/sirius/internal/source"
	"github.com/sirius-io/sirius/internal/synthetic"
	"github.com/sirius-io/sirius/internal/telemetry"
)

// Store is the read side the API depends on.
//
// It is declared here rather than in the storage package so the handlers can be
// exercised against a fake; the ClickHouse implementation satisfies it without
// knowing this interface exists.
type Store interface {
	Services(ctx context.Context, f model.ServiceFilter) ([]model.ServiceSummary, error)
	ServiceTrends(ctx context.Context, f model.ServiceTrendFilter) ([]model.ServiceTrend, error)
	Service(ctx context.Context, name string, f model.ServiceFilter) (model.ServiceDetail, error)
	Topology(ctx context.Context, f model.TopologyFilter) (model.Topology, error)
	Traces(ctx context.Context, f model.TraceFilter) ([]model.TraceSummary, error)
	Trace(ctx context.Context, id model.TraceID) (model.Trace, error)
	LinkedFrom(ctx context.Context, id model.TraceID, window model.TimeRange) ([]model.LinkedSpan, error)
	RED(ctx context.Context, f model.REDFilter) (model.REDSeries, error)
	Transactions(ctx context.Context, f model.TransactionFilter) ([]model.BusinessTransaction, error)
	TransactionDetail(ctx context.Context, f model.TransactionDetailFilter) (model.TransactionDetail, error)
	TransactionSeries(ctx context.Context, f model.TransactionSeriesFilter) (model.TransactionSeries, error)
	// SlowTraces is a transaction's slowest traces with their spans, for the
	// slow-methods panel; f.Sample is how many.
	SlowTraces(ctx context.Context, f model.TransactionDetailFilter) ([]model.Trace, error)
	Errors(ctx context.Context, f model.ErrorFilter) ([]model.ErrorClass, error)
	// Exceptions is the same window's failures by exception type and service.
	Exceptions(ctx context.Context, f model.ErrorFilter) ([]model.ExceptionGroup, error)
	Instances(ctx context.Context, f model.InstanceFilter) ([]model.ServiceInstance, error)
	Backends(ctx context.Context, f model.BackendFilter) ([]model.Backend, error)
	BackendDetail(ctx context.Context, f model.BackendFilter) (model.BackendDetail, error)
	Releases(ctx context.Context, f model.ReleaseFilter) ([]model.Release, error)
	RequestSummary(ctx context.Context, f model.RequestFilter) (model.RequestSummary, error)
	Requests(ctx context.Context, f model.RequestFilter) ([]model.RequestSample, error)
}

// Analyzer answers "why" for one symptom. It is an interface here for the same
// reason Store is: the handler is HTTP logic and is tested without one.
//
// It is optional. Root cause analysis reads the change log, which lives in the
// control plane, and the API is expected to serve the span store even when the
// control plane is unreachable.
type Analyzer interface {
	Analyze(ctx context.Context, req model.RCARequest) (model.RCAResult, error)
}

// ChangeLog is the control-plane side of Change Intelligence: what a pipeline
// did, and when.
//
// Like Analyzer it is optional. The API is expected to serve the span store
// even when PostgreSQL is unreachable, and the endpoints that need the change
// log say so with a 503 rather than pretending nothing was ever deployed.
type ChangeLog interface {
	Changes(ctx context.Context, f model.ChangeFilter) ([]model.ChangeEvent, error)
	Insert(ctx context.Context, e model.ChangeEvent) (model.ChangeEvent, error)
}

// Registry is the service registry: what telemetry discovered, paired with
// what a person knows. Optional, like the change log — the span store is
// serveable without a control plane.
type Registry interface {
	Registry(ctx context.Context, environment string) ([]model.ServiceRegistryEntry, error)
	RegistryEntry(ctx context.Context, service, environment string) (model.ServiceRegistryEntry, error)
	UpdateRegistryEntry(ctx context.Context, service, environment string, p model.RegistryPatch) (model.ServiceRegistryEntry, error)
	// SetRegistryRetired takes a service out of the console, or puts it back.
	SetRegistryRetired(ctx context.Context, service, environment string, retired bool) (model.ServiceRegistryEntry, error)
	// DeleteRegistryEntry removes the row outright. The last step of a purge.
	DeleteRegistryEntry(ctx context.Context, service, environment string) error
	// RetiredServices names what a telemetry-side list must leave out.
	RetiredServices(ctx context.Context, environment string) ([]string, error)
}

// Purger deletes one service's telemetry. Optional, and separate from Retention
// even though both write to ClickHouse: retention rewrites a TTL and takes
// effect at the next merge, while this is the one call in the API that deletes
// rows somebody asked for by name. Without it the purge route is not
// registered, so an instance with no span store cannot offer half of it.
type Purger interface {
	PurgeService(ctx context.Context, service, environment string) ([]string, error)
	PurgeTables() []string
}

// Provisioned is what SIRIUS wrote for a service itself — the objective and
// rules discovery creates when it first sees one. Optional, and used by exactly
// one route: a purge erases the service, and leaving behind rules that watch a
// name nothing will ever report under again is the registry disagreeing with
// itself. Rules a person wrote are never touched; they are somebody's work.
type Provisioned interface {
	DeleteAutomatic(ctx context.Context, service, environment string) (rules int, err error)
}

// Settings reads and writes the instance settings row. Optional.
type Settings interface {
	Settings(ctx context.Context) (model.InstanceSettings, error)
	SaveSettings(ctx context.Context, s model.InstanceSettings, updatedBy int64) (model.InstanceSettings, error)
}

// IngestEvents is the counter side of quick setup's diagnosis. Optional: with
// no control plane the panel still reports what the span store holds, it just
// cannot say why nothing arrived.
type IngestEvents interface {
	IngestSummary(ctx context.Context, f ingest.SummaryFilter) ([]ingest.Summary, error)
}

// Retention pushes a retention policy into the span store's TTLs. Optional,
// and separate from Store because Store reads and this writes. Purger is the
// other write, and the two are kept apart: this one changes a policy, that one
// deletes rows.
type Retention interface {
	ApplyRetention(ctx context.Context, policy model.RetentionPolicy) error
	RetentionTables() []string
}

// Alerts is the alerting control plane: rules, state, silences and channels.
// Optional, like every other control-plane dependency — without it the alerting
// endpoints are not registered.
type Alerts interface {
	Rules(ctx context.Context) ([]alerting.Rule, error)
	SaveRule(ctx context.Context, rule alerting.Rule) (alerting.Rule, error)
	DeleteRule(ctx context.Context, id int64) error

	Alerts(ctx context.Context, includeResolved bool, limit int) ([]alerting.State, error)
	AlertState(ctx context.Context, fingerprint string) (alerting.State, error)
	AlertSnapshot(ctx context.Context, fingerprint string) ([]byte, error)
	AcknowledgeAlert(ctx context.Context, fingerprint, by string, at time.Time) (alerting.State, error)

	Silences(ctx context.Context) ([]alerting.Silence, error)
	CreateSilence(ctx context.Context, s alerting.Silence, authorUserID int64) (alerting.Silence, error)
	DeleteSilence(ctx context.Context, id int64) error

	Channels(ctx context.Context) ([]notify.Channel, error)
	Channel(ctx context.Context, id int64) (notify.Channel, error)
	SaveChannel(ctx context.Context, channel notify.Channel) (notify.Channel, error)
	DeleteChannel(ctx context.Context, id int64) error
	Deliveries(ctx context.Context, limit int) ([]notify.Delivery, error)

	Policies(ctx context.Context) ([]alerting.Policy, error)
	SavePolicy(ctx context.Context, policy alerting.Policy) (alerting.Policy, error)
	DeletePolicy(ctx context.Context, id int64) error
}

// LogStore and MetricStore are the other two pillars, read from the same
// ClickHouse the span store lives in.
//
// They are optional and separate from Store rather than fields on it: a
// collector can be run with logs or metrics turned off, and an API pointed at
// such an instance should answer 404 on those routes instead of erroring on
// tables nothing writes to.
type LogStore interface {
	Logs(ctx context.Context, f model.LogFilter) ([]model.LogLine, error)
	LogVolume(ctx context.Context, f model.LogFilter, step time.Duration) (model.LogVolume, error)
	LogPatterns(ctx context.Context, f model.LogPatternFilter) ([]model.LogPattern, error)
}

// MetricStore answers the metric picker and one chart.
type MetricStore interface {
	MetricNames(ctx context.Context, f model.MetricSeriesFilter) ([]string, error)
	MetricSeries(ctx context.Context, f model.MetricSeriesFilter) ([]model.MetricSeriesInfo, error)
	Metric(ctx context.Context, q model.MetricQuery) (model.MetricResult, error)
}

// Analysis answers the two questions asked of a distribution: what does it
// look like, and what is different about the slow part of it.
type Analysis interface {
	Heatmap(ctx context.Context, f model.HeatmapFilter) (model.Heatmap, error)
	AttributeDiff(ctx context.Context, f model.AttributeDiffFilter) (model.AttributeDiffResult, error)
}

// Incidents is the incident control plane: the incidents, their timelines and
// the annotations drawn on every chart.
//
// Optional, like every other control-plane store: an instance with no
// PostgreSQL still serves telemetry, and the incident routes are simply not
// registered.
type Incidents interface {
	Incidents(ctx context.Context, f incident.Filter) ([]incident.Incident, error)
	Incident(ctx context.Context, id int64) (incident.Incident, error)
	CreateIncident(ctx context.Context, one incident.Incident, first incident.Event) (incident.Incident, error)
	UpdateIncident(ctx context.Context, one incident.Incident) (incident.Incident, error)
	AppendEvent(ctx context.Context, incidentID int64, event incident.Event) (incident.Event, error)
	Timeline(ctx context.Context, incidentID int64) ([]incident.Event, error)
	Annotations(ctx context.Context, f model.AnnotationFilter) ([]model.Annotation, error)
	CreateAnnotation(ctx context.Context, a model.Annotation) (model.Annotation, error)
	DeleteAnnotation(ctx context.Context, id int64) error
}

// Investigator is the phase 19 engine: the on-demand answers that are cheap
// enough to serve from a request thread, and the error fingerprints behind
// them.
//
// Optional, like every other analysis dependency. Without it the issue,
// anomaly, prediction, health, explain and playbook routes are not
// registered — which is a 404 rather than an endpoint that answers "no
// data" on an instance that never had the feature.
type Investigator interface {
	Issues(ctx context.Context, f model.IssueFilter) ([]model.Issue, error)
	Anomalies(ctx context.Context, service, environment string, window model.TimeRange, allowed []string) ([]model.Anomaly, error)
	Predictions(ctx context.Context, environment string, window model.TimeRange, allowed []string) ([]model.Prediction, error)
	Health(ctx context.Context, service, environment string, window model.TimeRange, allowed []string) (model.HealthScore, error)
	ExplainService(ctx context.Context, service, environment string, window model.TimeRange, allowed []string) (model.Explanation, error)
	Playbooks(ctx context.Context, service, environment string, window model.TimeRange, allowed []string) ([]playbook.Playbook, error)
	// Investigate runs the pipeline now. Only a scoped caller's view of an
	// incident needs it; everybody else is served what the worker stored.
	Investigate(ctx context.Context, req investigate.Request) (investigate.Investigation, error)
}

// Investigations reads what the worker computed about an incident.
//
// It is separate from Investigator because they are two different objects with
// two different costs: this one is a single indexed row, and the engine behind
// Investigator runs queries.
type Investigations interface {
	LatestInvestigation(ctx context.Context, incidentID int64) (investigate.Investigation, error)
}

// InvestigationQueue asks the worker for a fresh analysis. It is the whole of
// what the API is allowed to do with the pipeline: enqueue, and answer with
// what is already stored.
type InvestigationQueue interface {
	Request(incidentID int64) bool
}

// Notifier sends a message now, for the channel test endpoint. It is the
// dispatcher the evaluator uses, so a test proves the same path an alert takes.
type Notifier interface {
	Dispatch(ctx context.Context, channels []notify.Channel, message notify.Message, notification, groupKey string) error
}

// Options configures a Server.
type Options struct {
	Store       Store
	RCA         Analyzer
	Changes     ChangeLog
	Logger      *slog.Logger
	CORSOrigins []string
	Version     string
	// TrustedProxies are the peers whose X-Forwarded-For is believed. Empty
	// means the peer address is the client, whatever the header says.
	TrustedProxies []netip.Prefix
	// Source reads the code around a failure. Nil is no service connected.
	Source *source.Reader
	// Business reads customers and money from span attributes; the two
	// lists name the attributes, empty meaning the defaults.
	Business Business
	// Infrastructure reads hosts and containers from the metric pillar.
	// Nil removes the route.
	Infrastructure Infrastructure
	// Resources reads each service's use of its machine from the metric
	// pillar. Nil removes the route.
	Resources Resources
	// Databases reads statements and database metrics. Nil removes the route.
	Databases DatabaseReads
	// Profiles stores and reads pprof profiles. Nil removes the routes.
	Profiles                Profiles
	BusinessValueAttributes []string
	BusinessUserAttributes  []string

	// Auth resolves credentials. It is optional, and a nil one serves every
	// route unauthenticated — which is what the existing handler tests and
	// SIRIUS_AUTH_ENABLED=false rely on. Whether identity is actually enforced
	// is the Authenticator's own configuration, so there is one answer to
	// "is auth on" rather than two that can disagree.
	Auth *auth.Authenticator
	// Audit receives a row per mutating request. Nil discards them.
	Audit auth.AuditSink
	// Directory backs user and key administration. It is optional: without
	// one the admin endpoints are not registered at all, which is a 404
	// rather than a route that fails at the first click.
	Directory auth.Directory
	// Registry, Settings, IngestEvents and Retention back the admin panel and
	// quick setup. Each is optional and each absent one removes its routes,
	// for the same reason Directory does.
	Registry     Registry
	Settings     Settings
	IngestEvents IngestEvents
	Retention    Retention
	Purge        Purger
	Provisioned  Provisioned
	Alerts       Alerts
	Notifier     Notifier
	Incidents    Incidents
	Logs         LogStore
	Metrics      MetricStore
	// Analysis is phase 16. Absent, it removes its routes rather than
	// answering an empty result: "this instance does not analyse" and "there
	// was nothing to analyse" are different facts, and a 404 is the only one
	// of the two an operator can act on.
	Analysis Analysis
	// Investigator, Investigations and InvestigationQueue are phase 19. Each
	// absent one removes its routes, for the same reason every other analysis
	// dependency does.
	Investigator       Investigator
	Investigations     Investigations
	InvestigationQueue InvestigationQueue
	// TransactionRules is transaction detection: what the transaction list
	// leaves out. Absent, every entry point is listed.
	TransactionRules TransactionRules
	// ErrorRules is error detection: which failures are not errors. The
	// collector applies them; absent, the endpoints are not offered.
	ErrorRules ErrorRules
	// Dashboards are the ones people build; absent, not offered.
	Dashboards Dashboards
	// DatabaseActivity is a database's own wait states and top statements.
	DatabaseActivity DatabaseActivity
	// Synthetics is the synthetic checks and their results; Prober runs one
	// on demand. Absent, the endpoints are not offered.
	Synthetics SyntheticChecks
	// Agents is what the OpAMP agents last reported.
	Agents Agents
	Prober synthetic.Probe
	// TransactionThresholds are the static slow/very slow/stall thresholds
	// operators set per transaction. Absent, every transaction is graded
	// against its baseline.
	TransactionThresholds TransactionThresholdStore
	// Now is injectable so a test can assert the default time window instead
	// of guessing at it.
	Now func() time.Time
	// StreamInterval is how often the live stream polls the store. Zero uses
	// the default; a test sets it to milliseconds.
	StreamInterval time.Duration
	// Readiness are the dependencies /api/v1/ready checks. None means the
	// process is ready whenever it is up.
	Readiness []ReadinessCheck
	// Sampling is the collector's tail-sampling setting, as this instance is
	// configured. /health reports it: with sampling on, the raw-span views
	// (traces, request counts by grade) are a sample, and the console says so.
	Sampling Sampling
	// Workers, StorageStats and ControlPlaneStats feed /api/v1/system. Each
	// absent one leaves its section out.
	Workers           *telemetry.Workers
	StorageStats      func(context.Context) (model.StorageStats, error)
	ControlPlaneStats func(context.Context) (model.ControlPlaneStats, error)
}

// Server routes and serves the API.
type Server struct {
	store       Store
	rca         Analyzer
	changes     ChangeLog
	streamEvery time.Duration
	logger      *slog.Logger
	version     string
	now         func() time.Time
	origins     map[string]struct{}
	// anyOrigin is set by the "*" entry in the allow-list: every Origin is
	// echoed back. It is how the API is published on an address nobody knew at
	// configuration time — a DHCP lease, a container host, a machine reached by
	// a different IP from every network — without an allow-list entry per
	// address.
	anyOrigin bool

	trustedProxies []netip.Prefix

	source             *source.Reader
	business           Business
	infrastructure     Infrastructure
	resources          Resources
	profiles           Profiles
	databases          DatabaseReads
	businessValueAttrs []string
	businessUserAttrs  []string

	auth         *auth.Authenticator
	directory    auth.Directory
	registry     Registry
	purge        Purger
	provisioned  Provisioned
	settings     Settings
	ingestEvents IngestEvents
	retention    Retention
	alerts       Alerts
	notifier     Notifier
	incidents    Incidents
	logs         LogStore
	metrics      MetricStore
	analysis     Analysis

	investigator          Investigator
	scopedInvestigations  scopedInvestigations
	investigations        Investigations
	investigationQueue    InvestigationQueue
	transactionRules      TransactionRules
	errorRules            ErrorRules
	dashboards            Dashboards
	synthetics            SyntheticChecks
	agents                Agents
	prober                synthetic.Probe
	databaseActivity      DatabaseActivity
	transactionThresholds TransactionThresholdStore

	audit       auth.AuditSink
	authEnabled bool
	// loginLimiter throttles by client address, on top of the per-account
	// lockout: one stops an attacker grinding a single account, the other
	// stops them spraying one guess across many.
	loginLimiter *rateLimiter
	// allowed records which methods each pattern answers, so the 405 fallback
	// can be registered once per path with a complete Allow header.
	allowed map[string][]string

	readyChecks       []ReadinessCheck
	sampling          Sampling
	workers           *telemetry.Workers
	storageStats      func(context.Context) (model.StorageStats, error)
	controlPlaneStats func(context.Context) (model.ControlPlaneStats, error)
	routeStats        *routeStats
	startedAt         time.Time

	handler http.Handler
}

func NewServer(opts Options) (*Server, error) {
	if opts.Store == nil {
		return nil, errors.New("api: Server requires a Store")
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}

	if opts.Audit == nil {
		opts.Audit = auth.NopAudit{}
	}

	s := &Server{
		auth:         opts.Auth,
		directory:    opts.Directory,
		registry:     opts.Registry,
		purge:        opts.Purge,
		provisioned:  opts.Provisioned,
		settings:     opts.Settings,
		ingestEvents: opts.IngestEvents,
		retention:    opts.Retention,
		alerts:       opts.Alerts,
		notifier:     opts.Notifier,
		incidents:    opts.Incidents,
		logs:         opts.Logs,
		metrics:      opts.Metrics,
		analysis:     opts.Analysis,

		investigator:          opts.Investigator,
		investigations:        opts.Investigations,
		investigationQueue:    opts.InvestigationQueue,
		transactionRules:      opts.TransactionRules,
		errorRules:            opts.ErrorRules,
		dashboards:            opts.Dashboards,
		synthetics:            opts.Synthetics,
		agents:                opts.Agents,
		prober:                opts.Prober,
		databaseActivity:      opts.DatabaseActivity,
		transactionThresholds: opts.TransactionThresholds,

		loginLimiter: newRateLimiter(loginRateLimit, loginRateWindow),
		audit:        opts.Audit,
		authEnabled:  opts.Auth != nil && opts.Auth.Config().Enabled,
		store:        opts.Store,
		rca:          opts.RCA,
		changes:      opts.Changes,
		streamEvery:  opts.StreamInterval,
		logger:       opts.Logger,
		version:      opts.Version,
		now:          func() time.Time { return opts.Now().UTC() },
		origins:      make(map[string]struct{}, len(opts.CORSOrigins)),

		trustedProxies: opts.TrustedProxies,

		source:             opts.Source,
		business:           opts.Business,
		infrastructure:     opts.Infrastructure,
		resources:          opts.Resources,
		profiles:           opts.Profiles,
		databases:          opts.Databases,
		businessValueAttrs: opts.BusinessValueAttributes,
		businessUserAttrs:  opts.BusinessUserAttributes,

		readyChecks: opts.Readiness,
		sampling:    opts.Sampling,

		workers:           opts.Workers,
		storageStats:      opts.StorageStats,
		controlPlaneStats: opts.ControlPlaneStats,
		routeStats:        newRouteStats(),
		startedAt:         opts.Now().UTC(),
	}
	for _, origin := range opts.CORSOrigins {
		if origin == originWildcard {
			s.anyOrigin = true
			continue
		}
		s.origins[origin] = struct{}{}
	}

	if !s.authEnabled {
		s.logger.Warn("authentication is disabled: every endpoint is served to anyone who can reach it")
	}

	s.handler = requestID(s.recover(s.logRequests(secureHeaders(s.cors(refuseUnstorable(s.authenticate(s.routes())))))))
	return s, nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.handler.ServeHTTP(w, r) }

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	s.allowed = make(map[string][]string, 24)

	// A health check that needs a credential is a health check that pages when
	// the credential expires, so it is the one public route.
	s.route(mux, http.MethodGet, "/api/v1/health", "", s.handleHealth)
	s.route(mux, http.MethodGet, "/api/v1/ready", "", s.handleReady)

	s.route(mux, http.MethodGet, "/api/v1/services", auth.PermTelemetryRead, s.handleServices)
	// Not under /services/: a service may be called "trends".
	s.route(mux, http.MethodGet, "/api/v1/service-trends", auth.PermTelemetryRead, s.handleServiceTrends)
	s.route(mux, http.MethodGet, "/api/v1/services/{name}", auth.PermTelemetryRead, s.handleService)
	s.route(mux, http.MethodGet, "/api/v1/topology", auth.PermTelemetryRead, s.handleTopology)
	s.route(mux, http.MethodGet, "/api/v1/edges/red", auth.PermTelemetryRead, s.handleEdgeRED)
	s.route(mux, http.MethodGet, "/api/v1/topology/nodes", auth.PermTelemetryRead, s.handleTierNodes)
	s.route(mux, http.MethodGet, "/api/v1/transactions", auth.PermTelemetryRead, s.handleTransactions)
	s.route(mux, http.MethodGet, "/api/v1/transactions/detail", auth.PermTelemetryRead, s.handleTransactionDetail)
	s.route(mux, http.MethodGet, "/api/v1/transactions/series", auth.PermTelemetryRead, s.handleTransactionSeries)
	s.route(mux, http.MethodGet, "/api/v1/errors", auth.PermTelemetryRead, s.handleErrors)
	s.route(mux, http.MethodGet, "/api/v1/errors/exceptions", auth.PermTelemetryRead, s.handleExceptions)
	s.route(mux, http.MethodGet, "/api/v1/errors/source", auth.PermTelemetryRead, s.handleErrorSource)
	s.route(mux, http.MethodGet, "/api/v1/errors/cache-writers", auth.PermTelemetryRead, s.handleCacheWriters)
	s.route(mux, http.MethodGet, "/api/v1/requests", auth.PermTelemetryRead, s.handleRequests)
	s.route(mux, http.MethodGet, "/api/v1/requests/summary", auth.PermTelemetryRead, s.handleRequestSummary)
	s.route(mux, http.MethodGet, "/api/v1/services/{name}/instances", auth.PermTelemetryRead, s.handleServiceInstances)
	s.route(mux, http.MethodGet, "/api/v1/services/{name}/releases", auth.PermTelemetryRead, s.handleServiceReleases)
	s.route(mux, http.MethodGet, "/api/v1/services/{name}/memory", auth.PermTelemetryRead, s.handleServiceMemory)
	s.route(mux, http.MethodGet, "/api/v1/backends", auth.PermTelemetryRead, s.handleBackends)
	s.route(mux, http.MethodGet, "/api/v1/backends/{name}", auth.PermTelemetryRead, s.handleBackend)
	s.route(mux, http.MethodGet, "/api/v1/traces", auth.PermTelemetryRead, s.handleTraces)
	s.route(mux, http.MethodGet, "/api/v1/traces/{id}", auth.PermTelemetryRead, s.handleTrace)
	s.route(mux, http.MethodGet, "/api/v1/metrics/red", auth.PermTelemetryRead, s.handleRED)
	s.route(mux, http.MethodGet, "/api/v1/stream", auth.PermTelemetryRead, s.handleStream)
	s.route(mux, http.MethodPost, "/api/v1/rca", auth.PermRCARun, s.handleRCA)
	s.route(mux, http.MethodGet, "/api/v1/changes", auth.PermChangesRead, s.handleChanges)
	s.route(mux, http.MethodPost, "/api/v1/ingest/changes", auth.PermIngestWrite, s.handleIngestChange)

	s.authRoutes(mux)
	s.adminRoutes(mux)
	s.instanceRoutes(mux)
	s.applicationRoutes(mux)
	s.infrastructureRoutes(mux)
	s.resourceRoutes(mux)
	s.profileRoutes(mux)
	s.databaseRoutes(mux)
	s.setupRoutes(mux)
	s.alertRoutes(mux)
	s.incidentRoutes(mux)
	s.signalRoutes(mux)
	s.analysisRoutes(mux)
	s.callGraphRoutes(mux)
	s.investigationRoutes(mux)
	s.businessRoutes(mux)
	s.transactionRuleRoutes(mux)
	s.errorRuleRoutes(mux)
	s.dashboardRoutes(mux)
	s.syntheticRoutes(mux)
	s.agentRoutes(mux)
	s.databaseActivityRoutes(mux)
	s.transactionThresholdRoutes(mux)
	s.systemRoutes(mux)

	s.registerMethodFallbacks(mux)

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, codeNotFound, "no such endpoint: "+r.URL.Path)
	})

	return mux
}

// route registers a handler for one method, and remembers the method so the
// path can answer 405 for every other one.
//
// The permission is an argument rather than something a handler looks up: a
// route added without one is an argument the compiler asks for, not an open
// endpoint nobody noticed.
func (s *Server) route(mux *http.ServeMux, method, pattern string, perm auth.Permission, h handlerFunc) {
	mux.Handle(method+" "+pattern, s.routeStats.measure(method+" "+pattern, s.audited(method, pattern, s.require(perm, s.requireSection(pattern, s.handle(h))))))
	s.allowed[pattern] = append(s.allowed[pattern], method)
}

// registerMethodFallbacks gives every known path a handler for the methods it
// does not implement.
//
// Without it the catch-all would claim the request and report the path as
// missing, when the path is right and only the verb is wrong. It is registered
// once per pattern rather than once per route, because a path that answers two
// methods would otherwise register the same pattern twice and panic.
func (s *Server) registerMethodFallbacks(mux *http.ServeMux) {
	for pattern, methods := range s.allowed {
		allow := strings.Join(methods, ", ")
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Allow", allow)
			writeError(w, http.StatusMethodNotAllowed, codeMethodNotAllowed,
				r.Method+" is not allowed on "+pattern)
		})
	}
}

// handlerFunc lets a handler return an error instead of writing one, so the
// mapping from failure to status code lives in exactly one place.
type handlerFunc func(http.ResponseWriter, *http.Request) error

func (s *Server) handle(h handlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := h(w, r); err != nil {
			s.respondError(w, r, err)
		}
	}
}

// --- middleware -------------------------------------------------------------

// originWildcard is the allow-list entry that accepts whatever Origin the
// browser sends.
const originWildcard = "*"

// cors answers preflight requests and echoes the origins that were configured,
// or any origin at all when the allow-list holds "*".
//
// The origin is echoed rather than answered with a literal "*", in the wildcard
// case too, so a browser will send credentials once the console needs them: a
// literal "*" is rejected on a credentialed request.
func (s *Server) cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if _, ok := s.origins[origin]; (ok || s.anyOrigin) && origin != "" {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			if ok {
				// Without this the console cannot send its session cookie to an
				// API on another origin, which is exactly the development setup.
				// Only for an origin that was named: with "*" it would let any
				// page a signed-in person opens read SIRIUS as them.
				w.Header().Set("Access-Control-Allow-Credentials", "true")
			}
			w.Header().Add("Vary", "Origin")
			w.Header().Set("Access-Control-Expose-Headers", requestIDHeader)
		}

		if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PATCH, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, "+auth.CSRFHeader+", "+requestIDHeader)
			w.Header().Set("Access-Control-Max-Age", "600")
			w.WriteHeader(http.StatusNoContent)
			return
		}

		next.ServeHTTP(w, r)
	})
}

// statusRecorder remembers what was sent so the access log can report it.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (w *statusRecorder) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

// Flush and Unwrap keep the live stream working through this wrapper: a
// wrapper only carries the methods it declares, so without these the access
// log would silently cost the console its updates and leave the stream subject
// to the write timeout.
func (w *statusRecorder) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *statusRecorder) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// loggedPath is a path as a log may hold it. An invitation's token is the whole
// credential, and it is in the path.
func loggedPath(path string) string {
	const invitations = "/api/v1/invitations/"
	if rest, ok := strings.CutPrefix(path, invitations); ok && rest != "" {
		_, tail, _ := strings.Cut(rest, "/")
		return strings.TrimSuffix(invitations+"[token]/"+tail, "/")
	}
	return path
}

func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}

		next.ServeHTTP(rec, r)

		// Query strings carry service and operation names, which are the whole
		// point of an access log here.
		s.logger.Debug("request",
			"method", r.Method,
			"path", loggedPath(r.URL.Path),
			"query", r.URL.RawQuery,
			"status", rec.status,
			"request_id", w.Header().Get(requestIDHeader),
			"duration", time.Since(started))
	})
}

// recover keeps one bad request from taking the API process with it. An
// observability platform that dies on a malformed query is not one anyone can
// use during an incident.
func (s *Server) recover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if p := recover(); p != nil {
				s.logger.Error("handler panicked",
					"method", r.Method, "path", loggedPath(r.URL.Path), "request_id", w.Header().Get(requestIDHeader), "panic", p)
				writeError(w, http.StatusInternalServerError, codeInternal,
					"the request could not be completed")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// refuseUnstorable answers an address that is not text with a 400. A NUL or a
// broken UTF-8 sequence is a value neither store can hold or compare, so left to
// reach one it came back as a 500: a client's mistake counted as ours.
func refuseUnstorable(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query, err := url.QueryUnescape(r.URL.RawQuery)
		if err != nil || !storable(query) || !storable(r.URL.Path) {
			writeError(w, http.StatusBadRequest, codeBadRequest, "the address holds a character that is not text")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func storable(s string) bool { return utf8.ValidString(s) && !strings.ContainsRune(s, 0) }

// secureHeaders sets the handful of headers that apply to every response,
// including the error ones.
//
// They are set on the way in rather than in writeJSON: a 404 from the mux and
// a panic caught by the recover middleware never reach writeJSON, and those
// are exactly the responses an attacker is looking at. Nothing here is
// content-specific — the console's own policy lives with the console, which is
// the only part of this process that serves HTML.
func secureHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		// JSON that a browser is free to guess at is JSON that can be run.
		h.Set("X-Content-Type-Options", "nosniff")
		// An API URL carries the service and the window somebody was looking
		// at during an incident; it does not belong in a third party's logs.
		h.Set("Referrer-Policy", "no-referrer")
		// There is nothing here worth framing, and a framed API is a
		// clickjacking surface for the console beside it.
		h.Set("X-Frame-Options", "DENY")
		// Answers depend on who asked and are out of date in seconds. A handler
		// whose answer may be kept says so itself.
		h.Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}
