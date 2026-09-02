// Package config loads HELIOS settings from the environment.
//
// Every setting has a default that works against the bundled docker-compose
// stack, so a fresh checkout runs without a config file. Values are validated
// at load time: a bad number should stop the process at boot, not at the first
// request that happens to use it.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// LookupFunc resolves an environment variable. os.LookupEnv satisfies it; tests
// pass a map so they never touch the real environment.
type LookupFunc func(key string) (string, bool)

type Config struct {
	ClickHouse ClickHouseConfig
	Postgres   PostgresConfig
	Redis      RedisConfig
	API        APIConfig
	Console    ConsoleConfig
	Collector  CollectorConfig
	Profiling  ProfilingConfig
}

// ProfilingConfig controls the runtime profiles both binaries can expose.
type ProfilingConfig struct {
	// Addr is the pprof listener. Empty — the default — means no profiling
	// listener at all: /debug/pprof hands out heap dumps and the process
	// command line, so it is opt-in and belongs on a loopback or an internal
	// address, never beside the public API.
	Addr string
}

// Enabled reports whether a profiling listener was asked for.
func (c ProfilingConfig) Enabled() bool { return c.Addr != "" }

type ClickHouseConfig struct {
	Addr         string
	Database     string
	User         string
	Password     string
	DialTimeout  time.Duration
	MaxOpenConns int
}

type PostgresConfig struct {
	Host     string
	Port     int
	Database string
	User     string
	Password string
	SSLMode  string
	MaxConns int
}

// DSN builds a libpq URL. User and password are percent-encoded, because both
// routinely contain characters that would otherwise terminate the userinfo.
func (p PostgresConfig) DSN() string {
	u := url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(p.User, p.Password),
		Host:   fmt.Sprintf("%s:%d", p.Host, p.Port),
		Path:   "/" + p.Database,
	}
	q := u.Query()
	q.Set("sslmode", p.SSLMode)
	u.RawQuery = q.Encode()
	return u.String()
}

type RedisConfig struct {
	Addr     string
	Password string
	DB       int
}

type APIConfig struct {
	Addr            string
	ReadTimeout     time.Duration
	WriteTimeout    time.Duration
	ShutdownTimeout time.Duration
	CORSOrigins     []string
}

// ConsoleConfig is the listener the web console is published on.
//
// It is separate from the API listener rather than a path on it: the API is an
// integration surface that a scrape job or a curl during an incident reaches on
// a known port, and the console is a page people open. Giving each its own port
// means either can be firewalled without taking the other with it.
type ConsoleConfig struct {
	// Addr is the console listener. Empty disables the console entirely, which
	// is what a deployment that only wants the API should set.
	Addr string
}

// Enabled reports whether the console listener should be started.
func (c ConsoleConfig) Enabled() bool { return c.Addr != "" }

type CollectorConfig struct {
	OTLPGRPCAddr string
	OTLPHTTPAddr string

	// RingBufferSize bounds in-flight spans. When it fills, the pipeline spills
	// to the WAL rather than blocking the receiver.
	RingBufferSize int
	WALDir         string
	WALMaxBytes    int64

	BatchMaxSpans int
	BatchMaxDelay time.Duration

	// TraceAssemblyWindow is how long a trace stays open for late spans before
	// the sampler decides its fate.
	TraceAssemblyWindow time.Duration
	SamplingProbability float64
	PerServiceRateLimit int

	// ServiceGraphWindow is how long an unmatched span waits for the other
	// side of its call before the edge is inferred or given up on.
	ServiceGraphWindow time.Duration
	// ServiceGraphMaxPending bounds the matcher's memory. It is a cap on
	// spans held in flight, not a tuning knob for accuracy.
	ServiceGraphMaxPending int
}

func Load(lookup LookupFunc) (Config, error) {
	l := &loader{lookup: lookup}

	cfg := Config{
		ClickHouse: ClickHouseConfig{
			Addr:         l.str("HELIOS_CLICKHOUSE_ADDR", "127.0.0.1:9000"),
			Database:     l.str("HELIOS_CLICKHOUSE_DATABASE", "helios"),
			User:         l.str("HELIOS_CLICKHOUSE_USER", "helios"),
			Password:     l.str("HELIOS_CLICKHOUSE_PASSWORD", "helios_dev"),
			DialTimeout:  l.dur("HELIOS_CLICKHOUSE_DIAL_TIMEOUT", 10*time.Second),
			MaxOpenConns: l.int("HELIOS_CLICKHOUSE_MAX_CONNS", 8),
		},
		Postgres: PostgresConfig{
			Host: l.str("HELIOS_POSTGRES_HOST", "127.0.0.1"),
			// 5432 on the development host belongs to an unrelated service.
			Port:     l.int("HELIOS_POSTGRES_PORT", 15432),
			Database: l.str("HELIOS_POSTGRES_DATABASE", "helios"),
			User:     l.str("HELIOS_POSTGRES_USER", "helios"),
			Password: l.str("HELIOS_POSTGRES_PASSWORD", "helios_dev"),
			SSLMode:  l.str("HELIOS_POSTGRES_SSLMODE", "disable"),
			MaxConns: l.int("HELIOS_POSTGRES_MAX_CONNS", 8),
		},
		Redis: RedisConfig{
			Addr:     l.str("HELIOS_REDIS_ADDR", "127.0.0.1:6379"),
			Password: l.str("HELIOS_REDIS_PASSWORD", ""),
			DB:       l.int("HELIOS_REDIS_DB", 0),
		},
		API: APIConfig{
			Addr:            l.str("HELIOS_API_ADDR", ":8080"),
			ReadTimeout:     l.dur("HELIOS_API_READ_TIMEOUT", 15*time.Second),
			WriteTimeout:    l.dur("HELIOS_API_WRITE_TIMEOUT", 60*time.Second),
			ShutdownTimeout: l.dur("HELIOS_API_SHUTDOWN_TIMEOUT", 15*time.Second),
			CORSOrigins:     l.list("HELIOS_API_CORS_ORIGINS", []string{"http://localhost:5173"}),
		},
		Console: ConsoleConfig{
			Addr: l.str("HELIOS_CONSOLE_ADDR", ":8081"),
		},
		Profiling: ProfilingConfig{
			Addr: l.str("HELIOS_PPROF_ADDR", ""),
		},
		Collector: CollectorConfig{
			OTLPGRPCAddr:        l.str("HELIOS_OTLP_GRPC_ADDR", ":4317"),
			OTLPHTTPAddr:        l.str("HELIOS_OTLP_HTTP_ADDR", ":4318"),
			RingBufferSize:      l.int("HELIOS_RING_BUFFER_SIZE", 65536),
			WALDir:              l.str("HELIOS_WAL_DIR", "./data/wal"),
			WALMaxBytes:         l.int64("HELIOS_WAL_MAX_BYTES", 2<<30),
			BatchMaxSpans:       l.int("HELIOS_BATCH_MAX_SPANS", 10000),
			BatchMaxDelay:       l.dur("HELIOS_BATCH_MAX_DELAY", time.Second),
			TraceAssemblyWindow: l.dur("HELIOS_TRACE_ASSEMBLY_WINDOW", 10*time.Second),
			SamplingProbability: l.float("HELIOS_SAMPLING_PROBABILITY", 0.10),
			PerServiceRateLimit: l.int("HELIOS_PER_SERVICE_RATE_LIMIT", 500),

			ServiceGraphWindow:     l.dur("HELIOS_SERVICE_GRAPH_WINDOW", 10*time.Second),
			ServiceGraphMaxPending: l.int("HELIOS_SERVICE_GRAPH_MAX_PENDING", 50000),
		},
	}

	if err := l.err(); err != nil {
		return Config{}, err
	}
	if err := cfg.validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func (c Config) validate() error {
	var problems []string

	if c.ClickHouse.Database == "" {
		problems = append(problems, "HELIOS_CLICKHOUSE_DATABASE must not be empty")
	}
	if c.ClickHouse.Addr == "" {
		problems = append(problems, "HELIOS_CLICKHOUSE_ADDR must not be empty")
	}
	if c.Postgres.Port <= 0 || c.Postgres.Port > 65535 {
		problems = append(problems, "HELIOS_POSTGRES_PORT must be a valid port")
	}
	if c.Console.Enabled() && c.Console.Addr == c.API.Addr {
		problems = append(problems,
			"HELIOS_CONSOLE_ADDR and HELIOS_API_ADDR must differ; one listener cannot bind both")
	}
	if c.Profiling.Enabled() {
		// Sharing a port is a configuration error that would otherwise show up
		// as one of the two listeners silently failing to bind at boot.
		for _, other := range []struct{ name, addr string }{
			{"HELIOS_API_ADDR", c.API.Addr},
			{"HELIOS_CONSOLE_ADDR", c.Console.Addr},
			{"HELIOS_OTLP_HTTP_ADDR", c.Collector.OTLPHTTPAddr},
			{"HELIOS_OTLP_GRPC_ADDR", c.Collector.OTLPGRPCAddr},
		} {
			if other.addr != "" && c.Profiling.Addr == other.addr {
				problems = append(problems,
					"HELIOS_PPROF_ADDR must differ from "+other.name+"; the profiles are not a public surface")
			}
		}
	}
	if c.Collector.RingBufferSize <= 0 {
		problems = append(problems, "HELIOS_RING_BUFFER_SIZE must be positive")
	}
	if c.Collector.BatchMaxSpans <= 0 {
		problems = append(problems, "HELIOS_BATCH_MAX_SPANS must be positive")
	}
	if c.Collector.BatchMaxDelay <= 0 {
		problems = append(problems, "HELIOS_BATCH_MAX_DELAY must be positive")
	}
	if p := c.Collector.SamplingProbability; p < 0 || p > 1 {
		problems = append(problems, "HELIOS_SAMPLING_PROBABILITY must be between 0 and 1")
	}
	if c.Collector.PerServiceRateLimit < 0 {
		problems = append(problems, "HELIOS_PER_SERVICE_RATE_LIMIT must not be negative")
	}
	if c.Collector.TraceAssemblyWindow <= 0 {
		problems = append(problems, "HELIOS_TRACE_ASSEMBLY_WINDOW must be positive")
	}
	if c.Collector.ServiceGraphWindow <= 0 {
		problems = append(problems, "HELIOS_SERVICE_GRAPH_WINDOW must be positive")
	}
	if c.Collector.ServiceGraphMaxPending <= 0 {
		problems = append(problems, "HELIOS_SERVICE_GRAPH_MAX_PENDING must be positive")
	}

	if len(problems) > 0 {
		return errors.New("invalid configuration: " + strings.Join(problems, "; "))
	}
	return nil
}

// loader accumulates parse errors so one bad boot reports every problem at
// once instead of one per restart.
type loader struct {
	lookup   LookupFunc
	problems []string
}

func (l *loader) err() error {
	if len(l.problems) == 0 {
		return nil
	}
	return errors.New("invalid configuration: " + strings.Join(l.problems, "; "))
}

func (l *loader) raw(key string) (string, bool) { return l.lookup(key) }

func (l *loader) str(key, def string) string {
	if v, ok := l.raw(key); ok {
		return v
	}
	return def
}

func (l *loader) int(key string, def int) int {
	v, ok := l.raw(key)
	if !ok {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		l.problems = append(l.problems, fmt.Sprintf("%s=%q is not an integer", key, v))
		return def
	}
	return n
}

func (l *loader) int64(key string, def int64) int64 {
	v, ok := l.raw(key)
	if !ok {
		return def
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		l.problems = append(l.problems, fmt.Sprintf("%s=%q is not an integer", key, v))
		return def
	}
	return n
}

func (l *loader) float(key string, def float64) float64 {
	v, ok := l.raw(key)
	if !ok {
		return def
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		l.problems = append(l.problems, fmt.Sprintf("%s=%q is not a number", key, v))
		return def
	}
	return f
}

func (l *loader) dur(key string, def time.Duration) time.Duration {
	v, ok := l.raw(key)
	if !ok {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		l.problems = append(l.problems, fmt.Sprintf("%s=%q is not a duration", key, v))
		return def
	}
	return d
}

func (l *loader) list(key string, def []string) []string {
	v, ok := l.raw(key)
	if !ok {
		return def
	}
	if strings.TrimSpace(v) == "" {
		return nil
	}
	parts := strings.Split(v, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
