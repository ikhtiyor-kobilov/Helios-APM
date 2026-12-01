// Command helios is the HELIOS control plane: the HTTP API the console and
// every other client talk to. It also owns schema migrations for both stores, so a deployment has
// exactly one thing that may change the schema.
package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
	// The weekly report is scheduled in a named zone; a binary run outside the
	// image, on a host with no zoneinfo, must still know what Asia/Tashkent is.
	_ "time/tzdata"

	"github.com/helios-io/helios/internal/alerting"
	"github.com/helios-io/helios/internal/api"
	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/config"
	"github.com/helios-io/helios/internal/deploywatch"
	"github.com/helios-io/helios/internal/incident"
	"github.com/helios-io/helios/internal/intelligence/rca"
	"github.com/helios-io/helios/internal/investigate"
	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/notify"
	"github.com/helios-io/helios/internal/report"
	"github.com/helios-io/helios/internal/source"
	"github.com/helios-io/helios/internal/storage/clickhouse"
	"github.com/helios-io/helios/internal/storage/migrate"
	"github.com/helios-io/helios/internal/storage/postgres"
	"github.com/helios-io/helios/internal/synthetic"
	"github.com/helios-io/helios/internal/telemetry"
	"github.com/helios-io/helios/internal/versionwatch"
)

const usage = `helios — observability control plane

usage:
  helios serve       run the HTTP API
  helios migrate     apply ClickHouse and PostgreSQL schema migrations
  helios bootstrap   create the first owner account
  helios version     print the build version

  bootstrap flags:
    --reset-password   rewrite the password of an account that already exists,
                       which is how a lost owner password is recovered

environment:
  HELIOS_API_ADDR              default :8080
  HELIOS_API_CORS_ORIGINS      comma separated, default http://localhost:5173
  HELIOS_CLICKHOUSE_ADDR       default 127.0.0.1:9000
  HELIOS_POSTGRES_HOST/PORT    default 127.0.0.1:15432
  HELIOS_AUTH_ENABLED          default true; false serves every route openly
  HELIOS_BOOTSTRAP_EMAIL       the first owner's address
  HELIOS_BOOTSTRAP_PASSWORD    the first owner's password
  HELIOS_LOG_LEVEL             debug|info|warn|error   (default info)
  HELIOS_LOG_FORMAT            text|json               (default text)
`

// version is set at build time with -ldflags.
var version = "dev"

// auditBuffer is how many audit rows may be in flight before a request pays
// for its own write. Large enough to absorb a burst of administration, small
// enough that a stalled control plane is noticed rather than accumulated.
const auditBuffer = 256

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) < 2 {
		fmt.Print(usage)
		return errors.New("no command given")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	logger := telemetry.NewLogger(os.Getenv("HELIOS_LOG_LEVEL"), os.Getenv("HELIOS_LOG_FORMAT"))

	switch os.Args[1] {
	case "serve":
		cfg, err := config.Load(os.LookupEnv)
		if err != nil {
			return err
		}
		return runServe(ctx, cfg, logger)
	case "migrate":
		cfg, err := config.Load(os.LookupEnv)
		if err != nil {
			return err
		}
		return withRetries(ctx, logger, "migrate", migrateBackoff, func() error { return runMigrate(ctx, cfg, logger) })
	case "bootstrap":
		cfg, err := config.Load(os.LookupEnv)
		if err != nil {
			return err
		}
		return runBootstrap(ctx, cfg, logger, os.Args[2:])
	case "version":
		fmt.Println(version)
		return nil
	case "help", "-h", "--help":
		fmt.Print(usage)
		return nil
	default:
		fmt.Print(usage)
		return fmt.Errorf("unknown command %q", os.Args[1])
	}
}

// runServe starts the API.
//
// The console is not served here. It ships as its own image (helios-console)
// that proxies /api/ to this listener, so a front-end release neither rebuilds
// nor restarts the process that holds the background loops' leases.
//
// ClickHouse is required and PostgreSQL usually is not: every read endpoint
// reads the span store, so refusing to start without it would serve nothing,
// while the control plane is needed only to join a regression to a deploy.
// Losing that costs one term of the RCA score, which the response says out
// loud, and is not a reason to take the console offline.
//
// With authentication enabled the control plane stops being optional. Serving
// an unauthenticated API because the database happened to be down is exactly
// the failure this layer exists to prevent, so the process refuses to start.
func runServe(ctx context.Context, cfg config.Config, logger *slog.Logger) error {
	for _, retired := range cfg.Retired {
		logger.Warn(retired)
	}

	connectCtx, cancelConnect := context.WithTimeout(ctx, 60*time.Second)
	defer cancelConnect()

	chClient, err := clickhouse.Connect(connectCtx, cfg.ClickHouse)
	if err != nil {
		return fmt.Errorf("clickhouse: %w", err)
	}
	defer chClient.Close()

	// Every API read carries the row budget; the collector's inserts do not.
	queries := clickhouse.NewQueries(chClient).WithReadBudget(cfg.ClickHouse.MaxRowsToRead)
	// What /api/v1/ready asks. Not /health: that is liveness, and a container
	// restarted every time ClickHouse blinked would make the outage longer.
	readiness := []api.ReadinessCheck{{Name: "clickhouse", Check: chClient.Conn.Ping}}
	// The background loops report each tick here, for /api/v1/system.
	workers := telemetry.NewWorkers()
	var controlPlaneStats func(context.Context) (model.ControlPlaneStats, error)

	// The change log is optional. When it is missing every RCA response carries
	// a note saying deploy proximity did not contribute, and the timeline and
	// ingest endpoints answer 503, rather than either quietly scoring as though
	// nothing had been deployed or refusing to start.
	var (
		changeLog     api.ChangeLog
		rcaChanges    rca.ChangeLog
		authenticator *auth.Authenticator
		directory     auth.Directory
		auditSink     auth.AuditSink
		registry      api.Registry
		provisioned   api.Provisioned
		settings      api.Settings
		ingestEvents  api.IngestEvents
		// alerts and notifier are interfaces, assigned only when the control
		// plane is there: assigning a typed nil pointer to an interface
		// produces a non-nil interface, and the API would register endpoints
		// that panic on the first click.
		alerts     api.Alerts
		notifier   api.Notifier
		alertStore *postgres.AlertStore
		// Typed nil again: the API checks its dependency for nil, and a typed
		// nil pointer in an interface is not nil.
		dispatcher    *notify.Dispatcher
		incidentStore *postgres.IncidentStore
		// The phase 19 store. Typed nil here for the same reason every other
		// control-plane dependency is: a typed nil in an interface is not nil,
		// and the API's absent-dependency checks are what remove routes.
		investigationStore *postgres.InvestigationStore
		// The same reasoning for phase 17's saved views: no control plane, no
		// place to put them, so the endpoints do not exist.
		views *postgres.ViewStore
		// And phase 17's dashboards, for the same reason: a dashboard that
		// cannot be stored is worse than one that was never offered.
		dashboards *postgres.DashboardStore
		// Transaction detection rules live in the control plane too.
		transactionRules *postgres.TransactionRuleStore
		// Error detection rules: kept here, applied by the collector.
		errorRules *postgres.ErrorRuleStore
		// Synthetic checks and their results; the prober below runs them.
		synthetics *postgres.SyntheticStore
		// What the OpAMP agents last reported; the collector writes it.
		agents *postgres.AgentStore
		// The real-user-monitoring apps and their public keys.
		rumApps *postgres.RUMAppStore
		// changeStore is the concrete change log, for the deploy watcher's
		// verdicts, which the API's ChangeLog interface does not carry.
		changeStore *postgres.ChangeStore
	)
	if pgClient, err := postgres.Connect(connectCtx, cfg.Postgres); err != nil {
		if cfg.Auth.Enabled {
			return fmt.Errorf("control plane required for authentication: %w", err)
		}
		logger.Warn("control plane unavailable: change intelligence is disabled",
			"error", err, "postgres", fmt.Sprintf("%s:%d", cfg.Postgres.Host, cfg.Postgres.Port))
	} else {
		defer pgClient.Close()
		readiness = append(readiness, api.ReadinessCheck{Name: "postgres", Check: pgClient.Pool.Ping})
		controlPlaneStats = pgClient.ControlPlaneStats
		store := postgres.NewChangeStore(pgClient)
		changeLog, rcaChanges = store, store
		changeStore = store

		identity := postgres.NewIdentityStore(pgClient)
		directory = identity
		registry = postgres.NewRegistryStore(pgClient)
		provisioned = postgres.NewProvisionStore(pgClient)
		settings = postgres.NewSettingsStore(pgClient)
		ingestEvents = postgres.NewIngestStore(pgClient)
		alertStore = postgres.NewAlertStore(pgClient)
		incidentStore = postgres.NewIncidentStore(pgClient)
		investigationStore = postgres.NewInvestigationStore(pgClient)
		views = postgres.NewViewStore(pgClient)
		dashboards = postgres.NewDashboardStore(pgClient)
		transactionRules = postgres.NewTransactionRuleStore(pgClient)
		errorRules = postgres.NewErrorRuleStore(pgClient)
		synthetics = postgres.NewSyntheticStore(pgClient)
		agents = postgres.NewAgentStore(pgClient)
		rumApps = postgres.NewRUMAppStore(pgClient)

		// One dispatcher, shared by the evaluator and the channel test
		// endpoint: a test that took a different path would prove the wrong
		// thing.
		alerts = alertStore
		dispatcher = notify.NewDispatcher(notify.DispatcherOptions{
			Senders: []notify.Sender{
				notify.NewTelegramSender(notify.TelegramOptions{}),
				notify.NewWebhookSender(nil),
				notify.NewSlackSender(nil),
				notify.NewEmailSender(),
				notify.NewPagerDutySender(nil),
				notify.NewOpsgenieSender(nil),
			},
			Recorder: alertStore,
			Logger:   logger,
		})
		notifier = dispatcher

		buffered := auth.NewBufferedAudit(identity, logger, auditBuffer)
		defer func() {
			if err := buffered.Close(context.Background()); err != nil {
				logger.Warn("audit sink did not drain cleanly", "error", err)
			}
		}()
		auditSink = buffered

		if authenticator, err = auth.NewAuthenticator(auth.Options{
			Store: identity, Config: cfg.Auth, Logger: logger,
		}); err != nil {
			return err
		}
		if err := bootstrapOwner(ctx, authenticator, identity, cfg, logger); err != nil {
			return err
		}
	}

	analyzer, err := rca.New(rca.Options{Store: queries, Changes: rcaChanges, Logger: logger})
	if err != nil {
		return err
	}

	// The incident-engineering engine. It is built whichever stores exist: the
	// span store is required and everything else it reads — the change log, the
	// registry, past incidents — removes a term or a section when absent and
	// says so in the result's notes.
	engine, err := investigate.New(investigate.Options{
		Telemetry:  queries,
		Signals:    queries,
		Statements: queries,
		Hosts:      queries,
		Logs:       queries,
		Hotspots:   queries,
		// The rules the transaction list applies, so a hotspot is never a
		// request the operators excluded.
		TransactionRules: investigateTransactionRules(transactionRules),
		Changes:          investigateChanges(rcaChanges),
		Registry:         investigateRegistry(registry),
		Users:            queries,
		UserAttributes:   cfg.Business.UserAttributes,
		Logger:           logger,
	})
	if err != nil {
		return err
	}

	// The investigation worker, on the same pattern as the evaluator: one
	// goroutine here rather than a second binary, and an advisory lock of its
	// own so either replica may run either loop.
	//
	// It needs both control-plane stores. Without them the engine still serves
	// every per-service answer; only the incident-level ones are unavailable,
	// which is exactly the set of routes the API does not register.
	var investigationWorker *investigate.Worker
	if investigationStore != nil && incidentStore != nil {
		if investigationWorker, err = investigate.NewWorker(investigate.WorkerOptions{
			Engine:    engine,
			Store:     investigationStore,
			Incidents: incidentStore,
			Lock:      investigationStore.InvestigatorLock(),
			Logger:    logger,
			Observe:   workers.Observer("investigation"),
		}); err != nil {
			return err
		}
	}

	// Nil when the pillar is off, which is what removes its routes.
	var (
		logStore    api.LogStore
		metricStore api.MetricStore
		infraStore  api.Infrastructure
		resources   api.Resources
	)
	if cfg.Collector.LogsEnabled {
		logStore = queries
	}
	if cfg.Collector.MetricsEnabled {
		metricStore = queries
		// Hosts and containers are read from the metric pillar too.
		infraStore = queries
		resources = queries
	}

	// The weekly report reads whatever this instance has: the span store
	// always, incidents when the control plane is up.
	reportSources := &report.Sources{Services: queries.Services}
	if incidentStore != nil {
		reportSources.Incidents = incidentStore.Incidents
	}
	reportZone, err := time.LoadLocation(cfg.Report.Timezone)
	if err != nil {
		return fmt.Errorf("HELIOS_REPORT_TIMEZONE: %w", err)
	}
	reportSchedule, err := report.ParseSchedule(cfg.Report.Schedule, reportZone)
	if err != nil {
		return fmt.Errorf("HELIOS_REPORT_SCHEDULE: %w", err)
	}
	var reportRunner *report.Runner
	if alertStore != nil && dispatcher != nil {
		settingsStore, _ := settings.(*postgres.SettingsStore)
		reportRunner = report.NewRunner(report.RunnerOptions{
			Sources:      *reportSources,
			Schedule:     reportSchedule,
			ChannelNames: cfg.Report.Channels,
			Channels:     alertStore,
			Dispatch:     dispatcher,
			Lock:         alertStore.ReportLock(),
			Logger:       logger,
			Observe:      workers.Observer("weekly-report"),
			Language: func(ctx context.Context) string {
				if settingsStore == nil {
					return ""
				}
				current, err := settingsStore.Settings(ctx)
				if err != nil {
					return ""
				}
				return current.NotificationLanguage
			},
			ConsoleURL: func(ctx context.Context) string {
				if settingsStore == nil {
					return ""
				}
				current, err := settingsStore.Settings(ctx)
				if err != nil {
					return ""
				}
				return current.ConsoleURL
			},
		})
	}

	sources, err := source.Parse(cfg.Source.Map, cfg.Source.GitLabToken)
	if err != nil {
		return err
	}
	apiHandler, err := api.NewServer(api.Options{
		Source:      sources,
		Store:       queries,
		RCA:         analyzer,
		Changes:     changeLog,
		Logger:      logger,
		CORSOrigins: cfg.API.CORSOrigins,

		TrustedProxies: cfg.API.TrustedProxies,
		ReportSources:  reportSources,
		ReportSender:   reportSenderOrNil(reportRunner),
		Business:       queries,
		Infrastructure: infraStore,
		Resources:      resources,
		Databases:      queries,
		Profiles:       profileStore{Queries: queries, ProfileWriter: clickhouse.NewProfileWriter(chClient)},

		BusinessValueAttributes: cfg.Business.ValueAttributes,
		BusinessUserAttributes:  cfg.Business.UserAttributes,
		Version:                 version,
		Auth:                    authenticator,
		Directory:               directory,
		Audit:                   auditSink,
		Registry:                registry,
		Settings:                settings,
		// Retention and Purge are the two writes the API makes to the span
		// store, so both are handed the same Queries the reads go through
		// rather than a second connection nobody would think to configure.
		Retention: queries,
		Purge:     queries,
		// What discovery wrote for a service goes when the service is purged.
		Provisioned:  provisioned,
		IngestEvents: ingestEvents,
		Alerts:       alerts,
		Incidents:    apiIncidents(incidentStore),
		Notifier:     notifier,
		// The other two pillars come from the same Queries and are registered
		// only when the collector is storing them: an API that served
		// /api/v1/logs against a table nothing writes to would answer "no logs"
		// where the honest answer is "logs are turned off".
		Logs:    logStore,
		Metrics: metricStore,
		// The analysis endpoints need no switch of their own: they read the
		// spans every instance stores.
		Analysis: queries,
		// Phase 19. The engine answers the per-service questions from a
		// request thread because each is two or three bounded queries; the
		// incident-level answers are read from what the worker computed, and
		// the queue is the only way the API can ask for more.
		Investigator:          engine,
		Investigations:        investigateStore(investigationStore),
		InvestigationQueue:    investigationQueue(investigationWorker),
		Views:                 viewStore(views),
		Dashboards:            dashboardStore(dashboards),
		TransactionRules:      transactionRuleStore(transactionRules),
		ErrorRules:            errorRuleStore(errorRules),
		Synthetics:            syntheticStore(synthetics),
		Agents:                agentStore(agents),
		RUMApps:               rumAppStore(rumApps),
		RUMReader:             clickhouse.NewRUMReader(chClient),
		Prober:                synthetic.NewProber(),
		DatabaseActivity:      queries,
		TransactionThresholds: transactionThresholdStore(transactionRules),
		Readiness:             readiness,
		Sampling:              api.Sampling{Enabled: cfg.Collector.SamplingEnabled, Probability: cfg.Collector.SamplingProbability},
		Workers:               workers,
		StorageStats:          queries.StorageStats,
		ControlPlaneStats:     controlPlaneStats,
	})
	if err != nil {
		return err
	}

	// The evaluator runs here, as one goroutine, rather than as a second
	// binary: it reads the same two stores the API does, and a separate
	// deployable would double what an operator has to run for one loop. The
	// advisory lock is what makes two API replicas safe.
	if alertStore != nil {
		registryStore, _ := registry.(*postgres.RegistryStore)
		settingsStore, _ := settings.(*postgres.SettingsStore)

		runner := alerting.NewRunner(alerting.RunnerOptions{
			Store:            alertStore,
			Writer:           alertStore,
			Series:           queries,
			Transactions:     queries,
			Backends:         queries,
			Logs:             queries,
			Synthetics:       syntheticAvailability(synthetics),
			TransactionRules: transactionRuleSource(transactionRules),
			Thresholds:       transactionThresholdSource(transactionRules),
			Channels:         alertStore,
			Policies:         alertStore,
			Dispatch:         dispatcher,
			RCA:              analyzer,
			Runbooks:         registryStore,
			// Where a heartbeat rule reads its last sighting from. The span
			// store only answers for the evaluation window, so a service that
			// has been silent longer than that is not in it at all.
			Sightings: registryStore,
			Lock:      alertStore.EvaluatorLock(),
			Logger:    logger,
			Observe:   workers.Observer("alert-evaluator"),
			// The two halves of a burn rule: the promise from the control
			// plane, and the counts that judge it from the span store.
			// The evaluator opens an incident when an alert starts firing, so
			// the story of the outage outlives the alert row, which is
			// overwritten the next time the same series breaks.
			Incidents: alertingIncidents(incidentStore),
			ConsoleURL: func(ctx context.Context) string {
				if settingsStore == nil {
					return ""
				}
				current, err := settingsStore.Settings(ctx)
				if err != nil {
					return ""
				}
				return current.ConsoleURL
			},
			Language: func(ctx context.Context) string {
				if settingsStore == nil {
					return ""
				}
				current, err := settingsStore.Settings(ctx)
				if err != nil {
					return ""
				}
				return current.NotificationLanguage
			},
		})
		go runner.Run(ctx)

		// One poller per enabled Telegram channel, reconciled on a timer so a
		// bot configured from the console starts answering without a restart.
		go notify.NewTelegramSupervisor(alertStore,
			notify.NewTelegramSender(notify.TelegramOptions{}), runner, logger).Run(ctx)
	}

	if investigationWorker != nil {
		go investigationWorker.Run(ctx)
	}
	// Every deploy is judged a fixed time after it ships, whether or not
	// anybody opens its releases page; the verdict lands on the timeline and,
	// for a regression, on the deploy channels.
	if changeStore != nil {
		options := deploywatch.Options{
			Changes: changeStore, Releases: queries, Logger: logger,
			Delay: cfg.Deploy.VerdictDelay, ChannelNames: cfg.Deploy.Channels,
			Observe: workers.Observer("deploy-verdict"),
		}
		if alertStore != nil {
			settingsStore, _ := settings.(*postgres.SettingsStore)
			options.Lock = alertStore.DeployLock()
			options.Channels = alertStore
			if dispatcher != nil {
				options.Dispatch = dispatcher
			}
			options.Language = func(ctx context.Context) string {
				if settingsStore == nil {
					return ""
				}
				current, err := settingsStore.Settings(ctx)
				if err != nil {
					return ""
				}
				return current.NotificationLanguage
			}
			options.ConsoleURL = func(ctx context.Context) string {
				if settingsStore == nil {
					return ""
				}
				current, err := settingsStore.Settings(ctx)
				if err != nil {
					return ""
				}
				return current.ConsoleURL
			}
		}
		go deploywatch.New(options).Run(ctx)

		// A deploy no pipeline posted is still a new service.version in the
		// spans; it is written into the change log so the verdict above, the
		// RCA's deploy factor and "What changed" see it too.
		versions := versionwatch.Options{
			Telemetry: queries, Changes: changeStore, Logger: logger,
			Observe: workers.Observer("version-deploys"),
		}
		if alertStore != nil {
			versions.Lock = alertStore.VersionLock()
		}
		go versionwatch.New(versions).Run(ctx)
	}
	if reportRunner != nil {
		go reportRunner.Run(ctx)
	}
	// Synthetic checks run whether or not anybody opens their page: the
	// point is a signal at 03:00 when no real request arrives.
	if synthetics != nil {
		go synthetic.NewRunner(synthetic.Options{
			Store: synthetics, Prober: synthetic.NewProber(), Lock: synthetics.Lock(),
			Logger: logger, Observe: workers.Observer("synthetic-checks"),
		}).Run(ctx)
	}

	listeners := []listener{{name: "api", server: newHTTPServer(cfg, cfg.API.Addr, apiHandler)}}

	// Opt-in, and on its own listener: the profiles are an operator's tool,
	// not a route on the surface the console is published on.
	if cfg.Profiling.Enabled() {
		listeners = append(listeners, listener{
			name:   "pprof",
			server: telemetry.ProfilingServer(cfg.Profiling.Addr, logger),
		})
	}

	// Buffered for every listener: a second failure must not block its
	// goroutine while the first one is being shut down.
	serveErr := make(chan error, len(listeners))
	for _, l := range listeners {
		logger.Info(l.name+" listening",
			"addr", l.server.Addr, "version", version, "clickhouse", cfg.ClickHouse.Addr)
		go func() {
			if err := l.server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				serveErr <- fmt.Errorf("%s: %w", l.name, err)
			}
		}()
	}

	var failure error
	select {
	case failure = <-serveErr:
		logger.Error("listener failed, stopping the rest", "error", failure)
	case <-ctx.Done():
		logger.Info("shutdown signal received")
	}

	shutdownCtx, cancelShutdown := context.WithTimeout(
		context.WithoutCancel(context.Background()), cfg.API.ShutdownTimeout)
	defer cancelShutdown()

	for _, l := range listeners {
		if err := l.server.Shutdown(shutdownCtx); err != nil {
			failure = errors.Join(failure, fmt.Errorf("%s shutdown: %w", l.name, err))
		}
	}
	if failure != nil {
		return failure
	}
	logger.Info("stopped cleanly")
	return nil
}

// listener is one HTTP endpoint the serve command owns.
type listener struct {
	name   string
	server *http.Server
}

// newHTTPServer applies the API timeouts to a listener.
func newHTTPServer(cfg config.Config, addr string, h http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       cfg.API.ReadTimeout,
		WriteTimeout:      cfg.API.WriteTimeout,
		IdleTimeout:       120 * time.Second,
	}
}

func runMigrate(ctx context.Context, cfg config.Config, logger *slog.Logger) error {
	// ClickHouse first: the API can start without the control plane, but not
	// without the span store.
	chClient, err := clickhouse.Connect(ctx, cfg.ClickHouse)
	if err != nil {
		return err
	}
	defer chClient.Close()

	chFS, err := clickhouse.Migrations()
	if err != nil {
		return err
	}
	if err := applyAll(ctx, "clickhouse", chFS, clickhouse.NewMigrator(chClient), logger); err != nil {
		return err
	}

	pgClient, err := postgres.Connect(ctx, cfg.Postgres)
	if err != nil {
		return err
	}
	defer pgClient.Close()

	pgFS, err := postgres.Migrations()
	if err != nil {
		return err
	}
	return applyAll(ctx, "postgres", pgFS, postgres.NewMigrator(pgClient), logger)
}

func applyAll(ctx context.Context, store string, fsys fs.FS, driver migrate.Driver, logger *slog.Logger) error {
	migrations, err := migrate.Parse(fsys)
	if err != nil {
		return fmt.Errorf("%s: %w", store, err)
	}

	applied, err := migrate.Apply(ctx, driver, migrations)
	if err != nil {
		return fmt.Errorf("%s: %w", store, err)
	}

	if len(applied) == 0 {
		logger.Info("schema already current", "store", store, "migrations", len(migrations))
		return nil
	}
	logger.Info("migrations applied", "store", store, "versions", applied)
	return nil
}

// bootstrapOwner creates the first owner at startup when the environment names
// one, and warns when an instance has authentication on and nobody to use it.
func bootstrapOwner(ctx context.Context, a *auth.Authenticator, store auth.Directory, cfg config.Config, logger *slog.Logger) error {
	if cfg.Auth.BootstrapEmail != "" && cfg.Auth.BootstrapPassword != "" {
		user, created, err := a.Bootstrap(ctx, cfg.Auth.BootstrapEmail, cfg.Auth.BootstrapPassword)
		if err != nil {
			return fmt.Errorf("bootstrap: %w", err)
		}
		if created {
			logger.Info("first owner created", "email", user.Email)
			return nil
		}
	}

	if !cfg.Auth.Enabled {
		return nil
	}
	count, err := store.CountUsers(ctx)
	if err != nil {
		return fmt.Errorf("count users: %w", err)
	}
	if count == 0 {
		// There is no default account and no default password, so an instance
		// in this state serves the login screen and refuses every credential.
		// Saying so at boot is the difference between a five-minute fix and an
		// afternoon.
		logger.Warn("no accounts exist: nobody can log in until `helios bootstrap` is run, " +
			"or HELIOS_BOOTSTRAP_EMAIL and HELIOS_BOOTSTRAP_PASSWORD are set")
	}
	return nil
}

// runBootstrap creates the first owner, or resets an existing account's
// password.
//
// The reset is the documented recovery from a lost owner password, and it is
// reachable only from the command line: an endpoint that rewrote a password
// without knowing the old one would be the way into every instance.
func runBootstrap(ctx context.Context, cfg config.Config, logger *slog.Logger, args []string) error {
	var reset bool
	for _, arg := range args {
		switch arg {
		case "--reset-password":
			reset = true
		default:
			return fmt.Errorf("unknown flag %q", arg)
		}
	}

	if cfg.Auth.BootstrapEmail == "" || cfg.Auth.BootstrapPassword == "" {
		return errors.New("set HELIOS_BOOTSTRAP_EMAIL and HELIOS_BOOTSTRAP_PASSWORD first")
	}

	connectCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	pgClient, err := postgres.Connect(connectCtx, cfg.Postgres)
	if err != nil {
		return fmt.Errorf("postgres: %w", err)
	}
	defer pgClient.Close()

	identity := postgres.NewIdentityStore(pgClient)
	authenticator, err := auth.NewAuthenticator(auth.Options{Store: identity, Config: cfg.Auth, Logger: logger})
	if err != nil {
		return err
	}

	if reset {
		user, err := authenticator.ResetPassword(ctx, cfg.Auth.BootstrapEmail, cfg.Auth.BootstrapPassword)
		if err != nil {
			return err
		}
		fmt.Printf("password reset for %s; every session of that account has been ended\n", user.Email)
		return nil
	}

	user, created, err := authenticator.Bootstrap(ctx, cfg.Auth.BootstrapEmail, cfg.Auth.BootstrapPassword)
	if err != nil {
		return err
	}
	if !created {
		return errors.New("this instance already has accounts; use --reset-password to change one")
	}
	fmt.Printf("owner %s created\n", user.Email)
	return nil
}

// apiIncidents and alertingIncidents keep a nil *postgres.IncidentStore from
// becoming a non-nil interface holding a nil pointer.
//
// Both consumers decide whether the feature exists by comparing the interface
// against nil — the API to unregister its routes, the evaluator to skip
// tracking — and a typed nil would pass that check and then panic on the first
// call.
func apiIncidents(store *postgres.IncidentStore) api.Incidents {
	if store == nil {
		return nil
	}
	return store
}

// The phase 19 typed-nil guards. A nil *postgres.InvestigationStore inside a
// non-nil interface is not nil, and the API's absent-dependency checks are what
// remove routes — so a control plane that failed to connect has to arrive as a
// genuine nil interface rather than as a pointer that panics on first use.

func investigateStore(store *postgres.InvestigationStore) api.Investigations {
	if store == nil {
		return nil
	}
	return store
}

func investigateChanges(store investigateChangeLog) investigate.ChangeLog {
	if store == nil {
		return nil
	}
	return store
}

// investigateChangeLog is the shape rcaChanges already has, named here so the
// nil guard above can take it without the caller asserting a type.
type investigateChangeLog = rca.ChangeLog

func investigateRegistry(store api.Registry) investigate.Registry {
	if store == nil {
		return nil
	}
	return store
}

func investigationQueue(worker *investigate.Worker) api.InvestigationQueue {
	if worker == nil {
		return nil
	}
	return worker
}

func alertingIncidents(store *postgres.IncidentStore) alerting.Incidents {
	if store == nil {
		return nil
	}
	return incident.NewTracker(store, slog.Default())
}

// viewStore turns a possibly-nil concrete store into an interface value that
// is nil when the store is. A typed nil inside an interface is not nil, and
// the API removes routes by checking for nil.
func viewStore(store *postgres.ViewStore) api.Views {
	if store == nil {
		return nil
	}
	return store
}

func transactionRuleStore(store *postgres.TransactionRuleStore) api.TransactionRules {
	if store == nil {
		return nil
	}
	return store
}

// errorRuleStore keeps a nil store a nil interface, so the API leaves the
// endpoints out rather than offering ones that panic.
// The two below keep a nil store a nil interface: a typed nil would register
// the routes and read the rule, and panic on the first call.
func agentStore(store *postgres.AgentStore) api.Agents {
	if store == nil {
		return nil
	}
	return store
}

func rumAppStore(store *postgres.RUMAppStore) api.RUMApps {
	if store == nil {
		return nil
	}
	return store
}

func syntheticStore(store *postgres.SyntheticStore) api.SyntheticChecks {
	if store == nil {
		return nil
	}
	return store
}

func syntheticAvailability(store *postgres.SyntheticStore) alerting.SyntheticAvailability {
	if store == nil {
		return nil
	}
	return store
}

func errorRuleStore(store *postgres.ErrorRuleStore) api.ErrorRules {
	if store == nil {
		return nil
	}
	return store
}

func investigateTransactionRules(store *postgres.TransactionRuleStore) investigate.TransactionRules {
	if store == nil {
		return nil
	}
	return store
}

func transactionRuleSource(store *postgres.TransactionRuleStore) alerting.TransactionRules {
	if store == nil {
		return nil
	}
	return store
}

func transactionThresholdStore(store *postgres.TransactionRuleStore) api.TransactionThresholdStore {
	if store == nil {
		return nil
	}
	return store
}

func transactionThresholdSource(store *postgres.TransactionRuleStore) alerting.TransactionThresholdSource {
	if store == nil {
		return nil
	}
	return store
}

func reportSenderOrNil(runner *report.Runner) api.ReportSender {
	if runner == nil {
		return nil
	}
	return runner
}

// dashboardStore does the same for dashboards.
func dashboardStore(store *postgres.DashboardStore) api.Dashboards {
	if store == nil {
		return nil
	}
	return store
}

// profileStore is the profiling pillar: the writer for uploads, the queries
// for the reads.
type profileStore struct {
	*clickhouse.Queries
	*clickhouse.ProfileWriter
}
