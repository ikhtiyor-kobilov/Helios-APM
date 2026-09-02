// Command helios is the HELIOS control plane: the HTTP API and the embedded
// console. It also owns schema migrations for both stores, so a deployment has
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

	"github.com/helios-io/helios/internal/api"
	"github.com/helios-io/helios/internal/config"
	"github.com/helios-io/helios/internal/console"
	"github.com/helios-io/helios/internal/intelligence/rca"
	"github.com/helios-io/helios/internal/storage/clickhouse"
	"github.com/helios-io/helios/internal/storage/migrate"
	"github.com/helios-io/helios/internal/storage/postgres"
	"github.com/helios-io/helios/internal/telemetry"
)

const usage = `helios — observability control plane

usage:
  helios serve      run the HTTP API
  helios migrate    apply ClickHouse and PostgreSQL schema migrations
  helios version    print the build version

environment:
  HELIOS_API_ADDR              default :8080
  HELIOS_CONSOLE_ADDR          default :8081, empty to serve no console
  HELIOS_API_CORS_ORIGINS      comma separated, default http://localhost:5173
  HELIOS_CLICKHOUSE_ADDR       default 127.0.0.1:9000
  HELIOS_POSTGRES_HOST/PORT    default 127.0.0.1:15432
  HELIOS_LOG_LEVEL             debug|info|warn|error   (default info)
  HELIOS_LOG_FORMAT            text|json               (default text)
`

// version is set at build time with -ldflags.
var version = "dev"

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
		return runMigrate(ctx, cfg, logger)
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

// runServe starts the read API and, unless it is disabled, the console.
//
// Both are served by one process because they are one deployment: the console
// is a static bundle compiled into this binary, and giving it a container of
// its own would add a service to operate for no isolation anyone benefits from.
// They listen on separate ports so the two can be exposed independently.
//
// ClickHouse is required and PostgreSQL is not: every read endpoint reads the
// span store, so refusing to start without it would serve nothing, while the
// control plane is needed only to join a regression to a deploy. Losing that
// costs one term of the RCA score, which the response says out loud, and is
// not a reason to take the console offline.
func runServe(ctx context.Context, cfg config.Config, logger *slog.Logger) error {
	connectCtx, cancelConnect := context.WithTimeout(ctx, 60*time.Second)
	defer cancelConnect()

	chClient, err := clickhouse.Connect(connectCtx, cfg.ClickHouse)
	if err != nil {
		return fmt.Errorf("clickhouse: %w", err)
	}
	defer chClient.Close()

	queries := clickhouse.NewQueries(chClient)

	// The change log is optional. When it is missing every RCA response carries
	// a note saying deploy proximity did not contribute, and the timeline and
	// ingest endpoints answer 503, rather than either quietly scoring as though
	// nothing had been deployed or refusing to start.
	var (
		changeLog  api.ChangeLog
		rcaChanges rca.ChangeLog
	)
	if pgClient, err := postgres.Connect(connectCtx, cfg.Postgres); err != nil {
		logger.Warn("control plane unavailable: change intelligence is disabled",
			"error", err, "postgres", fmt.Sprintf("%s:%d", cfg.Postgres.Host, cfg.Postgres.Port))
	} else {
		defer pgClient.Close()
		store := postgres.NewChangeStore(pgClient)
		changeLog, rcaChanges = store, store
	}

	analyzer, err := rca.New(rca.Options{Store: queries, Changes: rcaChanges, Logger: logger})
	if err != nil {
		return err
	}

	apiHandler, err := api.NewServer(api.Options{
		Store:       queries,
		RCA:         analyzer,
		Changes:     changeLog,
		Logger:      logger,
		CORSOrigins: cfg.API.CORSOrigins,
		Version:     version,
	})
	if err != nil {
		return err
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

	if cfg.Console.Enabled() {
		assets, err := consoleAssets()
		if err != nil {
			return fmt.Errorf("console assets: %w", err)
		}
		// The same API handler, mounted under /api/ on the console port. The
		// app then calls its own origin and needs no CORS entry per address it
		// happens to be published on.
		consoleHandler, err := console.Handler(console.Options{
			Assets: assets,
			API:    apiHandler,
			Logger: logger,
		})
		if err != nil {
			return err
		}
		listeners = append(listeners,
			listener{name: "console", server: newHTTPServer(cfg, cfg.Console.Addr, consoleHandler)})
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

// newHTTPServer applies the API timeouts to every listener. The console serves
// the API too, so a second set of numbers would only mean one of them is the
// one that actually applies.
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
