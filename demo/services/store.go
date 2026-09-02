package main

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// demoSchema is created by every service that queries, so bringing the stack up
// in any order works. All statements are idempotent.
const demoSchema = `
CREATE TABLE IF NOT EXISTS carts (
    id          BIGSERIAL PRIMARY KEY,
    customer_id INTEGER NOT NULL,
    total_cents INTEGER NOT NULL DEFAULT 0,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_carts_customer ON carts (customer_id);

CREATE TABLE IF NOT EXISTS orders (
    id          BIGSERIAL PRIMARY KEY,
    customer_id INTEGER NOT NULL,
    status      TEXT NOT NULL DEFAULT 'pending',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_orders_customer ON orders (customer_id, created_at DESC);

CREATE TABLE IF NOT EXISTS payments (
    id           BIGSERIAL PRIMARY KEY,
    customer_id  INTEGER NOT NULL,
    amount_cents INTEGER NOT NULL,
    status       TEXT NOT NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS items (
    sku         TEXT PRIMARY KEY,
    name        TEXT NOT NULL,
    price_cents INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS stock (
    sku      TEXT PRIMARY KEY,
    on_hand  INTEGER NOT NULL DEFAULT 100,
    reserved INTEGER NOT NULL DEFAULT 0
);
`

// store runs the demo's database and cache work.
//
// The queries are real. Simulated database spans would carry invented
// durations, and the whole point of the demo is that the analysis engine is
// looking at genuine telemetry.
type store struct {
	pool   *pgxpool.Pool
	redis  *redis.Client
	dbName string
}

func openStore(ctx context.Context, cfg serviceConfig) (*store, error) {
	s := &store{}

	if cfg.needsPostgres() {
		// ParseConfig, not New: pool settings have to be in place before the
		// pool is built. Mutating pool.Config() afterwards changes a copy and
		// silently leaves the default pool size in force.
		poolCfg, err := pgxpool.ParseConfig(cfg.PostgresDSN)
		if err != nil {
			return nil, fmt.Errorf("postgres dsn: %w", err)
		}
		poolCfg.MaxConns = int32(cfg.PostgresMaxConns)
		// The database name is reported on every db span, so take it from the
		// DSN rather than restating it.
		s.dbName = poolCfg.ConnConfig.Database

		pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
		if err != nil {
			return nil, fmt.Errorf("postgres: %w", err)
		}

		if err := pool.Ping(ctx); err != nil {
			pool.Close()
			return nil, fmt.Errorf("ping postgres: %w", err)
		}
		if _, err := pool.Exec(ctx, demoSchema); err != nil {
			pool.Close()
			return nil, fmt.Errorf("create demo schema: %w", err)
		}
		if err := seed(ctx, pool); err != nil {
			pool.Close()
			return nil, err
		}
		s.pool = pool
	}

	if cfg.needsRedis() {
		client := redis.NewClient(&redis.Options{
			Addr:     cfg.RedisAddr,
			Password: cfg.RedisPassword,
			DB:       cfg.RedisDB,
		})
		if err := client.Ping(ctx).Err(); err != nil {
			_ = client.Close()
			return nil, fmt.Errorf("ping redis: %w", err)
		}
		s.redis = client
	}

	return s, nil
}

func (s *store) Close() {
	if s.pool != nil {
		s.pool.Close()
	}
	if s.redis != nil {
		_ = s.redis.Close()
	}
}

// Query runs one declared query inside its own client span.
func (s *store) Query(ctx context.Context, q Query) error {
	if s.pool == nil {
		return errors.New("this service has no database pool")
	}

	ctx, span := tracer().Start(ctx,
		fmt.Sprintf("%s %s", q.Operation, q.Table),
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(dbAttributes("postgresql", s.dbName, q.Operation, q.Table, q.Statement)...),
	)
	defer span.End()

	args, argErr := queryArgs(q)
	if argErr != nil {
		span.RecordError(argErr)
		span.SetStatus(codes.Error, argErr.Error())
		return argErr
	}

	var err error
	switch q.Operation {
	case "SELECT":
		rows, qerr := s.pool.Query(ctx, q.Statement, args...)
		if qerr == nil {
			for rows.Next() {
			}
			err = rows.Err()
			rows.Close()
		} else {
			err = qerr
		}
	case "INSERT", "UPDATE", "DELETE":
		_, err = s.pool.Exec(ctx, q.Statement, args...)
	default:
		err = fmt.Errorf("unsupported operation %q", q.Operation)
	}

	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		return fmt.Errorf("%s %s: %w", q.Operation, q.Table, err)
	}
	span.SetStatus(codes.Ok, "")
	return nil
}

// Cache runs one declared cache operation inside its own client span.
func (s *store) Cache(ctx context.Context, op CacheOp) error {
	if s.redis == nil {
		return errors.New("this service has no cache client")
	}

	key := fmt.Sprintf("%s:%d", op.Key, randomCustomer())

	ctx, span := tracer().Start(ctx,
		fmt.Sprintf("%s %s", op.Operation, op.Key),
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			attribute.String("db.system", "redis"),
			attribute.String("db.system.name", "redis"),
			attribute.String("db.operation.name", op.Operation),
			attribute.String("db.query.text", op.Operation+" "+op.Key),
		),
	)
	defer span.End()

	err := s.redis.Get(ctx, key).Err()
	if errors.Is(err, redis.Nil) {
		// A cache miss is normal traffic, not a failure. Refill it so the
		// hit rate looks like a real service's.
		err = s.redis.Set(ctx, key, "session-token", 5*time.Minute).Err()
	}
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		return fmt.Errorf("cache %s: %w", op.Operation, err)
	}
	span.SetStatus(codes.Ok, "")
	return nil
}

// Publish emits a producer span. There is no real broker in the demo stack:
// adding one would cost memory the host does not have, and the span is what the
// service graph needs.
func (s *store) Publish(ctx context.Context, topic string) {
	_, span := tracer().Start(ctx,
		"publish "+topic,
		trace.WithSpanKind(trace.SpanKindProducer),
		trace.WithAttributes(
			attribute.String("messaging.system", "kafka"),
			attribute.String("messaging.operation.type", "publish"),
			attribute.String("messaging.operation", "publish"),
			attribute.String("messaging.destination.name", topic),
		),
	)
	defer span.End()

	// A publish is fast and does not wait for a consumer.
	time.Sleep(time.Duration(300+rand.Intn(700)) * time.Microsecond)
	span.SetStatus(codes.Ok, "")
}

func seed(ctx context.Context, pool *pgxpool.Pool) error {
	const seedSQL = `
INSERT INTO items (sku, name, price_cents) VALUES
    ('SKU-1001', 'Mechanical keyboard', 12900),
    ('SKU-1002', 'Ultrawide monitor',   47900),
    ('SKU-1003', 'Standing desk',       59900),
    ('SKU-1004', 'Noise cancelling headset', 24900),
    ('SKU-1005', 'Webcam 4K',           15900)
ON CONFLICT (sku) DO NOTHING;

INSERT INTO stock (sku, on_hand) SELECT sku, 500 FROM items
ON CONFLICT (sku) DO NOTHING;

INSERT INTO carts (customer_id, total_cents)
SELECT g, (g * 137) % 50000 FROM generate_series(1, 200) AS g
ON CONFLICT DO NOTHING;

INSERT INTO orders (customer_id, status)
SELECT g, 'completed' FROM generate_series(1, 200) AS g
ON CONFLICT DO NOTHING;
`
	if _, err := pool.Exec(ctx, seedSQL); err != nil {
		return fmt.Errorf("seed demo data: %w", err)
	}
	return nil
}

// queryArgs builds the argument list a statement declares. An unknown generator
// is a programming error in the topology, not a runtime condition, so it is
// reported rather than silently substituted.
func queryArgs(q Query) ([]any, error) {
	if len(q.Args) == 0 {
		return nil, nil
	}

	args := make([]any, 0, len(q.Args))
	for _, name := range q.Args {
		switch name {
		case "customer":
			args = append(args, randomCustomer())
		case "sku":
			args = append(args, randomSKU())
		case "amount":
			args = append(args, rand.Intn(20000)+500)
		case "status":
			args = append(args, "captured")
		default:
			return nil, fmt.Errorf("query %s %s declares unknown argument %q",
				q.Operation, q.Table, name)
		}
	}
	return args, nil
}

var skus = []string{"SKU-1001", "SKU-1002", "SKU-1003", "SKU-1004", "SKU-1005"}

func randomCustomer() int { return rand.Intn(200) + 1 }
func randomSKU() string   { return skus[rand.Intn(len(skus))] }
