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
	"os"
	"os/signal"
	"syscall"

	"github.com/helios-io/helios/internal/config"
	"github.com/helios-io/helios/internal/storage/clickhouse"
	"github.com/helios-io/helios/internal/storage/migrate"
	"github.com/helios-io/helios/internal/storage/postgres"
	"github.com/helios-io/helios/internal/telemetry"
)

const usage = `helios — observability control plane

usage:
  helios migrate    apply ClickHouse and PostgreSQL schema migrations
  helios version    print the build version

environment:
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
