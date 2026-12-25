// Package config loads SIRIUS settings from the environment.
//
// Every setting has a default that works against the bundled docker-compose
// stack, so a fresh checkout runs without a config file. Values are validated
// at load time: a bad number should stop the process at boot, not at the first
// request that happens to use it.
package config

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/sirius-io/sirius/internal/model"
)

// LookupFunc resolves an environment variable. os.LookupEnv satisfies it; tests
// pass a map so they never touch the real environment.
type LookupFunc func(key string) (string, bool)

type Config struct {
	ClickHouse ClickHouseConfig
	Postgres   PostgresConfig
	API        APIConfig
	Collector  CollectorConfig
	Profiling  ProfilingConfig
	Auth       AuthConfig
	// Source says where each service's code lives, for the lines shown around a
	// failure. See internal/source.
	Source SourceConfig
	// Business names the span attributes read as money and as the person
	// behind a request. Empty uses the built-in lists.
	Business BusinessConfig
	// Deploy is the deploy watcher: when a deploy is judged, and where a
	// regression is announced.
	Deploy DeployConfig
	// Retired describes settings that are set but no longer do anything,
	// one sentence each, for the process to log at start.
	Retired []string
}

// DeployConfig configures the deploy watcher.
type DeployConfig struct {
	// Channels are notification channel names a regressed deploy is
	// announced on. Empty: verdicts are only shown on the change timeline.
	Channels []string
	// VerdictDelay is how long a new build serves before it is judged.
	VerdictDelay time.Duration
}

// SourceConfig connects services to their code.
type SourceConfig struct {
	// Map is a JSON object from service name to repository.
	Map string
	// GitLabToken reads the projects in Map that are on GitLab: read_repository
	// is all it needs.
	GitLabToken string
}

// BusinessConfig lists attribute names in order of preference.
type BusinessConfig struct {
	ValueAttributes []string
	UserAttributes  []string
}

// AuthConfig controls identity: how a password is hashed, how long a session
// lives, and what a run of failed logins costs.
type AuthConfig struct {
	// Enabled false serves every route unauthenticated. It exists for the
	// local development loop and for the integration suite; the API logs a
	// warning on every start while it is off, and the operator documentation
	// says it is not a production setting.
	Enabled bool

	// SessionTTL is absolute: a session stops working this long after it was
	// minted however much it is used, so a stolen cookie eventually expires.
	SessionTTL time.Duration
	// SessionIdleTimeout ends a session that stopped being used. It is checked
	// against last_seen_at, which is written at most once a minute — touching
	// a session on every request would turn a read-mostly API into a
	// write-per-request one.
	SessionIdleTimeout time.Duration
	// CookieSecure marks the session cookie HTTPS-only. Off by default because
	// the stack is routinely reached over plain HTTP on a LAN address, and a
	// cookie the browser refuses to send is a login screen that never ends.
	CookieSecure bool

	Argon2MemoryKiB   uint32
	Argon2Time        uint32
	Argon2Parallelism uint8

	LoginMaxAttempts int
	LoginLockout     time.Duration

	// BootstrapEmail and BootstrapPassword create the first owner when the
	// users table is empty. There is no default account: an instance nobody
	// bootstrapped refuses every credential, which is the right behaviour for
	// a tool about to hold production traces.
	BootstrapEmail    string
	BootstrapPassword string

	// IngestRequireKey makes the ingest paths demand an API key carrying the
	// ingest scope. Off until quick setup mints those keys, so upgrading does
	// not silently stop a running collector.
	IngestRequireKey bool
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
	// MaxRowsToRead is the API's read budget per query (SIRIUS_CLICKHOUSE_MAX_ROWS_TO_READ).
	MaxRowsToRead uint64
}

type PostgresConfig struct {
	Host     string
	Port     int
	Database string
	User     string
	Password string
	SSLMode  string
	MaxConns int
	// SecretsKey encrypts the secrets kept in the control plane that have to
	// be read back: second-factor seeds and channel tokens. Base64 of 32
	// bytes; several, comma-separated, while one replaces another. Empty
	// stores them as they are.
	SecretsKey string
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

type APIConfig struct {
	Addr            string
	ReadTimeout     time.Duration
	WriteTimeout    time.Duration
	ShutdownTimeout time.Duration
	CORSOrigins     []string
	// TrustedProxies are the addresses whose X-Forwarded-For is believed.
	// Empty means none: the peer address is the client, and a header anyone
	// can write cannot move the login limiter or the audit log.
	TrustedProxies []netip.Prefix
}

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
	// BatchFlushTimeout bounds one insert; past it the batch goes to the WAL.
	BatchFlushTimeout time.Duration

	// LogsEnabled and MetricsEnabled turn the other two pillars on. Each gets
	// its own ring buffer, WAL and batcher, so the three are switches and not
	// one: an instance that only wants traces should not pay for two idle
	// buffers, and a collector receiving logs it cannot store should refuse
	// them at the door rather than accept and drop them.
	LogsEnabled    bool
	MetricsEnabled bool

	// TraceAssemblyWindow is how long a trace stays open for late spans before
	// the sampler decides its fate.
	TraceAssemblyWindow time.Duration
	SamplingProbability float64
	PerServiceRateLimit int
	// SamplingEnabled turns tail sampling on. It defaults to off: switching it
	// on is a decision about which telemetry stops being stored, and no
	// instance should discover that an upgrade made it for them.
	SamplingEnabled bool
	// SamplingMaxTraces bounds how many traces are held open at once. Past it
	// the oldest is decided early — with less information, but never dropped.
	SamplingMaxTraces int

	// ServiceGraphWindow is how long an unmatched span waits for the other
	// side of its call before the edge is inferred or given up on.
	ServiceGraphWindow time.Duration
	// ServiceGraphMaxPending bounds the matcher's memory. It is a cap on
	// spans held in flight, not a tuning knob for accuracy.
	ServiceGraphMaxPending int

	// SelfMetricsEnabled makes the collector ingest its own pipeline health as
	// a service named `sirius`. Off by default since 2026-09-30: SIRIUS is for
	// the applications it is pointed at, and its own row in their service
	// list, map and SLO pages was noise to every user who had not asked for
	// it. The same counters are logged as `pipeline stats` every thirty
	// seconds either way.
	SelfMetricsEnabled bool
	// SelfMetricsEnvironment labels those points. It is separate from the
	// instance's default environment because the collector is infrastructure:
	// an operator watching production usually wants SIRIUS itself in the same
	// view, and an operator who does not can move it here without moving
	// everything else.
	SelfMetricsEnvironment string

	// AutoProvision gives a service the default objective and alert rules of
	// internal/provision the first time it is seen. On by default: an instance
	// that watches nothing until somebody writes a rule is silent in exactly
	// the week a new service is most likely to break. Turning it off provisions
	// nothing and leaves what was already written in place.
	AutoProvision bool

	// HTTPErrors is the server response statuses counted as errors, as
	// a classic APM counts them: 400-505 by default, `off` for OpenTelemetry's
	// statuses alone (SIRIUS_ERROR_HTTP_STATUS).
	HTTPErrors model.HTTPErrorRange
}

func Load(lookup LookupFunc) (Config, error) {
	l := &loader{lookup: lookup}

	cfg := Config{
		ClickHouse: ClickHouseConfig{
			Addr:         l.str("SIRIUS_CLICKHOUSE_ADDR", "127.0.0.1:9000"),
			Database:     l.str("SIRIUS_CLICKHOUSE_DATABASE", "sirius"),
			User:         l.str("SIRIUS_CLICKHOUSE_USER", "sirius"),
			Password:     l.str("SIRIUS_CLICKHOUSE_PASSWORD", "sirius_dev"),
			DialTimeout:  l.dur("SIRIUS_CLICKHOUSE_DIAL_TIMEOUT", 10*time.Second),
			MaxOpenConns: l.int("SIRIUS_CLICKHOUSE_MAX_CONNS", 16),
			// Rows one API read may scan before ClickHouse stops it; 0 is
			// unbounded. Two billion is a week of spans at ~3,000 a second.
			MaxRowsToRead: uint64(l.int64("SIRIUS_CLICKHOUSE_MAX_ROWS_TO_READ", 2_000_000_000)),
		},
		Postgres: PostgresConfig{
			Host: l.str("SIRIUS_POSTGRES_HOST", "127.0.0.1"),
			// 5432 on the development host belongs to an unrelated service.
			Port:     l.int("SIRIUS_POSTGRES_PORT", 15432),
			Database: l.str("SIRIUS_POSTGRES_DATABASE", "sirius"),
			User:     l.str("SIRIUS_POSTGRES_USER", "sirius"),
			Password: l.str("SIRIUS_POSTGRES_PASSWORD", "sirius_dev"),
			SSLMode:  l.str("SIRIUS_POSTGRES_SSLMODE", "disable"),
			MaxConns: l.int("SIRIUS_POSTGRES_MAX_CONNS", 8),

			SecretsKey: l.str("SIRIUS_SECRETS_KEY", ""),
		},
		API: APIConfig{
			Addr:            l.str("SIRIUS_API_ADDR", ":8080"),
			ReadTimeout:     l.dur("SIRIUS_API_READ_TIMEOUT", 15*time.Second),
			WriteTimeout:    l.dur("SIRIUS_API_WRITE_TIMEOUT", 60*time.Second),
			ShutdownTimeout: l.dur("SIRIUS_API_SHUTDOWN_TIMEOUT", 15*time.Second),
			CORSOrigins:     l.list("SIRIUS_API_CORS_ORIGINS", []string{"http://localhost:5173"}),
			TrustedProxies:  l.prefixes("SIRIUS_API_TRUSTED_PROXIES"),
		},
		Profiling: ProfilingConfig{
			Addr: l.str("SIRIUS_PPROF_ADDR", ""),
		},
		Collector: CollectorConfig{
			OTLPGRPCAddr:        l.str("SIRIUS_OTLP_GRPC_ADDR", ":4317"),
			OTLPHTTPAddr:        l.str("SIRIUS_OTLP_HTTP_ADDR", ":4318"),
			RingBufferSize:      l.int("SIRIUS_RING_BUFFER_SIZE", 65536),
			WALDir:              l.str("SIRIUS_WAL_DIR", "./data/wal"),
			WALMaxBytes:         l.int64("SIRIUS_WAL_MAX_BYTES", 2<<30),
			BatchMaxSpans:       l.int("SIRIUS_BATCH_MAX_SPANS", 10000),
			BatchMaxDelay:       l.dur("SIRIUS_BATCH_MAX_DELAY", time.Second),
			BatchFlushTimeout:   l.dur("SIRIUS_BATCH_FLUSH_TIMEOUT", 30*time.Second),
			LogsEnabled:         l.boolean("SIRIUS_LOGS_ENABLED", true),
			MetricsEnabled:      l.boolean("SIRIUS_METRICS_ENABLED", true),
			TraceAssemblyWindow: l.dur("SIRIUS_TRACE_ASSEMBLY_WINDOW", 10*time.Second),
			SamplingProbability: l.float("SIRIUS_SAMPLING_PROBABILITY", 0.10),
			PerServiceRateLimit: l.int("SIRIUS_PER_SERVICE_RATE_LIMIT", 500),
			SamplingEnabled:     l.boolean("SIRIUS_SAMPLING_ENABLED", false),
			SamplingMaxTraces:   l.int("SIRIUS_SAMPLING_MAX_TRACES", 10000),

			SelfMetricsEnabled:     l.boolean("SIRIUS_SELF_METRICS_ENABLED", false),
			AutoProvision:          l.boolean("SIRIUS_AUTO_PROVISION", true),
			HTTPErrors:             l.httpErrors("SIRIUS_ERROR_HTTP_STATUS"),
			SelfMetricsEnvironment: l.str("SIRIUS_SELF_METRICS_ENVIRONMENT", "production"),

			ServiceGraphWindow:     l.dur("SIRIUS_SERVICE_GRAPH_WINDOW", 30*time.Second),
			ServiceGraphMaxPending: l.int("SIRIUS_SERVICE_GRAPH_MAX_PENDING", 50000),
		},
		Deploy: DeployConfig{
			Channels:     l.list("SIRIUS_DEPLOY_CHANNELS", nil),
			VerdictDelay: l.dur("SIRIUS_DEPLOY_VERDICT_DELAY", 15*time.Minute),
		},
		Source: SourceConfig{
			Map:         l.str("SIRIUS_SOURCE_MAP", ""),
			GitLabToken: l.str("SIRIUS_SOURCE_GITLAB_TOKEN", ""),
		},
		Business: BusinessConfig{
			ValueAttributes: l.list("SIRIUS_BUSINESS_VALUE_ATTRIBUTES", nil),
			UserAttributes:  l.list("SIRIUS_BUSINESS_USER_ATTRIBUTES", nil),
		},
		Auth: AuthConfig{
			Enabled:            l.boolean("SIRIUS_AUTH_ENABLED", true),
			SessionTTL:         l.dur("SIRIUS_SESSION_TTL", 720*time.Hour),
			SessionIdleTimeout: l.dur("SIRIUS_SESSION_IDLE_TIMEOUT", 24*time.Hour),
			CookieSecure:       l.boolean("SIRIUS_SESSION_COOKIE_SECURE", false),
			// 64 MiB, three passes, four lanes: about 60ms on this host, which
			// is slow enough to matter to an attacker and fast enough that a
			// login does not feel broken.
			Argon2MemoryKiB:   l.uint32("SIRIUS_ARGON2_MEMORY_KIB", 65536),
			Argon2Time:        l.uint32("SIRIUS_ARGON2_TIME", 3),
			Argon2Parallelism: l.uint8("SIRIUS_ARGON2_PARALLELISM", 4),
			LoginMaxAttempts:  l.int("SIRIUS_LOGIN_MAX_ATTEMPTS", 5),
			LoginLockout:      l.dur("SIRIUS_LOGIN_LOCKOUT", 15*time.Minute),
			BootstrapEmail:    l.str("SIRIUS_BOOTSTRAP_EMAIL", ""),
			BootstrapPassword: l.str("SIRIUS_BOOTSTRAP_PASSWORD", ""),
			IngestRequireKey:  l.boolean("SIRIUS_INGEST_REQUIRE_KEY", false),
		},
	}

	// The console left this binary for an image of its own
	// (web/console/Dockerfile). The listener's setting is not an error, so
	// an old compose file still starts, but it is said out loud.
	if v, _ := lookup("SIRIUS_CONSOLE_ADDR"); v != "" {
		cfg.Retired = append(cfg.Retired,
			"SIRIUS_CONSOLE_ADDR is set but no longer used: the console is served by the sirius-console image, which proxies /api/ to this listener")
	}
	// The weekly report was taken out on 2026-12-02 to keep SIRIUS small.
	for _, key := range []string{"SIRIUS_REPORT_CHANNELS", "SIRIUS_REPORT_SCHEDULE", "SIRIUS_REPORT_TIMEZONE"} {
		if v, _ := lookup(key); v != "" {
			cfg.Retired = append(cfg.Retired, key+" is set but no longer used: the weekly report was removed")
		}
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
		problems = append(problems, "SIRIUS_CLICKHOUSE_DATABASE must not be empty")
	}
	if c.ClickHouse.Addr == "" {
		problems = append(problems, "SIRIUS_CLICKHOUSE_ADDR must not be empty")
	}
	if c.Postgres.Port <= 0 || c.Postgres.Port > 65535 {
		problems = append(problems, "SIRIUS_POSTGRES_PORT must be a valid port")
	}
	if c.Profiling.Enabled() {
		// Sharing a port is a configuration error that would otherwise show up
		// as one of the two listeners silently failing to bind at boot.
		for _, other := range []struct{ name, addr string }{
			{"SIRIUS_API_ADDR", c.API.Addr},
			{"SIRIUS_OTLP_HTTP_ADDR", c.Collector.OTLPHTTPAddr},
			{"SIRIUS_OTLP_GRPC_ADDR", c.Collector.OTLPGRPCAddr},
		} {
			if other.addr != "" && c.Profiling.Addr == other.addr {
				problems = append(problems,
					"SIRIUS_PPROF_ADDR must differ from "+other.name+"; the profiles are not a public surface")
			}
		}
	}
	if c.Collector.RingBufferSize <= 0 {
		problems = append(problems, "SIRIUS_RING_BUFFER_SIZE must be positive")
	}
	if c.Collector.BatchMaxSpans <= 0 {
		problems = append(problems, "SIRIUS_BATCH_MAX_SPANS must be positive")
	}
	if c.Collector.BatchMaxDelay <= 0 {
		problems = append(problems, "SIRIUS_BATCH_MAX_DELAY must be positive")
	}
	if p := c.Collector.SamplingProbability; p < 0 || p > 1 {
		problems = append(problems, "SIRIUS_SAMPLING_PROBABILITY must be between 0 and 1")
	}
	if c.Collector.PerServiceRateLimit < 0 {
		problems = append(problems, "SIRIUS_PER_SERVICE_RATE_LIMIT must not be negative")
	}
	if c.Collector.SamplingEnabled && c.Collector.SamplingMaxTraces <= 0 {
		problems = append(problems, "SIRIUS_SAMPLING_MAX_TRACES must be positive when sampling is on")
	}
	if c.Collector.TraceAssemblyWindow <= 0 {
		problems = append(problems, "SIRIUS_TRACE_ASSEMBLY_WINDOW must be positive")
	}
	if c.Collector.ServiceGraphWindow <= 0 {
		problems = append(problems, "SIRIUS_SERVICE_GRAPH_WINDOW must be positive")
	}
	if c.Collector.ServiceGraphMaxPending <= 0 {
		problems = append(problems, "SIRIUS_SERVICE_GRAPH_MAX_PENDING must be positive")
	}

	problems = append(problems, c.Auth.problems()...)

	if len(problems) > 0 {
		return errors.New("invalid configuration: " + strings.Join(problems, "; "))
	}
	return nil
}

// problems reports what is wrong with the identity settings.
//
// These are checked at boot rather than at first use: a session TTL that does
// not parse should stop the process, not surface as a login that mysteriously
// never persists.
func (a AuthConfig) problems() []string {
	var problems []string

	if a.SessionTTL <= 0 {
		problems = append(problems, "SIRIUS_SESSION_TTL must be positive")
	}
	if a.SessionIdleTimeout <= 0 {
		problems = append(problems, "SIRIUS_SESSION_IDLE_TIMEOUT must be positive")
	}
	if a.SessionIdleTimeout > a.SessionTTL {
		problems = append(problems,
			"SIRIUS_SESSION_IDLE_TIMEOUT must not exceed SIRIUS_SESSION_TTL; an idle window past the absolute one never fires")
	}
	// Below 8 MiB Argon2id stops being memory-hard, which is the whole reason
	// it was chosen over a plain hash.
	if a.Argon2MemoryKiB < 8192 {
		problems = append(problems, "SIRIUS_ARGON2_MEMORY_KIB must be at least 8192")
	}
	if a.Argon2Time < 1 {
		problems = append(problems, "SIRIUS_ARGON2_TIME must be at least 1")
	}
	if a.Argon2Parallelism < 1 {
		problems = append(problems, "SIRIUS_ARGON2_PARALLELISM must be at least 1")
	}
	if a.LoginMaxAttempts < 1 {
		problems = append(problems, "SIRIUS_LOGIN_MAX_ATTEMPTS must be at least 1")
	}
	if a.LoginLockout < 0 {
		problems = append(problems, "SIRIUS_LOGIN_LOCKOUT must not be negative")
	}
	if a.BootstrapEmail != "" && a.BootstrapPassword == "" {
		problems = append(problems,
			"SIRIUS_BOOTSTRAP_EMAIL was set without SIRIUS_BOOTSTRAP_PASSWORD; the first owner cannot be created without one")
	}

	return problems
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

func (l *loader) httpErrors(key string) model.HTTPErrorRange {
	v, _ := l.raw(key)
	r, err := model.ParseHTTPErrorRange(v)
	if err != nil {
		l.problems = append(l.problems, fmt.Sprintf("%s: %v", key, err))
		return model.DefaultHTTPErrorRange
	}
	return r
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

// prefixes reads a comma-separated list of CIDRs or bare addresses; a bare
// address is its own single-host prefix.
func (l *loader) prefixes(key string) []netip.Prefix {
	var out []netip.Prefix
	for _, v := range l.list(key, nil) {
		if p, err := netip.ParsePrefix(v); err == nil {
			out = append(out, p.Masked())
			continue
		}
		a, err := netip.ParseAddr(v)
		if err != nil {
			l.problems = append(l.problems, fmt.Sprintf("%s: %q is neither an address nor a CIDR", key, v))
			continue
		}
		a = a.Unmap()
		out = append(out, netip.PrefixFrom(a, a.BitLen()))
	}
	return out
}

func (l *loader) boolean(key string, def bool) bool {
	v, ok := l.raw(key)
	// An empty value is treated as absent. Compose interpolates an unset
	// variable to "", so a stack whose .env predates a new switch would
	// otherwise fail to boot on a variable nobody has ever set.
	if !ok || strings.TrimSpace(v) == "" {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		l.problems = append(l.problems, fmt.Sprintf("%s=%q is not a boolean", key, v))
		return def
	}
	return b
}

// uint32 and uint8 exist because the Argon2 API takes those widths, and a
// parameter that overflows should be reported here rather than wrap silently
// into a weaker hash.
func (l *loader) uint32(key string, def uint32) uint32 {
	v, ok := l.raw(key)
	if !ok {
		return def
	}
	n, err := strconv.ParseUint(v, 10, 32)
	if err != nil {
		l.problems = append(l.problems, fmt.Sprintf("%s=%q is not a 32-bit unsigned integer", key, v))
		return def
	}
	return uint32(n)
}

func (l *loader) uint8(key string, def uint8) uint8 {
	v, ok := l.raw(key)
	if !ok {
		return def
	}
	n, err := strconv.ParseUint(v, 10, 8)
	if err != nil {
		l.problems = append(l.problems, fmt.Sprintf("%s=%q is not an 8-bit unsigned integer", key, v))
		return def
	}
	return uint8(n)
}
