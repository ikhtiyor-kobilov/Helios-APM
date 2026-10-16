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
	"net/netip"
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
	API        APIConfig
	Console    ConsoleConfig
	Collector  CollectorConfig
	Profiling  ProfilingConfig
	Auth       AuthConfig
	// Diagnostics is where the generated incident commands should run. It is
	// configuration rather than discovery: an instance cannot tell from
	// telemetry whether the operator has a kubectl, and offering a `docker
	// compose logs` to a Kubernetes deployment is worse than offering nothing.
	Diagnostics DiagnosticsConfig
	// Actions is where an approved playbook step is sent. Empty turns the
	// feature off and the console shows the steps as text only.
	Actions ActionsConfig
	// Business names the span attributes read as money and as the person
	// behind a request. Empty uses the built-in lists.
	Business BusinessConfig
	// Report is the weekly summary: where it goes and when.
	Report ReportConfig
	// Deploy is the deploy watcher: when a deploy is judged, and where a
	// regression is announced.
	Deploy DeployConfig
}

// DeployConfig configures the deploy watcher.
type DeployConfig struct {
	// Channels are notification channel names a regressed deploy is
	// announced on. Empty: verdicts are only shown on the change timeline.
	Channels []string
	// VerdictDelay is how long a new build serves before it is judged.
	VerdictDelay time.Duration
}

// ReportConfig schedules the weekly report.
type ReportConfig struct {
	// Channels are notification channel names. Empty: the report is only
	// read in the console.
	Channels []string
	// Schedule is a weekday and a time, like "mon 09:00", in Timezone.
	Schedule string
	Timezone string
}

// BusinessConfig lists attribute names in order of preference.
type BusinessConfig struct {
	ValueAttributes []string
	UserAttributes  []string
}

// ActionsConfig is the operator's runbook endpoint. HELIOS posts to it and
// runs nothing itself.
type ActionsConfig struct {
	WebhookURL string
	// WebhookSecret signs every request (HMAC-SHA256). Optional, and
	// strongly advised: without it the endpoint cannot tell HELIOS from
	// anybody else who found its address.
	WebhookSecret string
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
// DiagnosticsConfig shapes the commands the playbook engine generates. It
// never causes anything to be executed: HELIOS renders the text and an
// operator decides.
type DiagnosticsConfig struct {
	// Platform is docker, kubernetes, or empty for the platform-independent
	// commands only.
	Platform string
	// Namespace and Project are substituted into the generated commands so a
	// paste works without editing.
	Namespace string
	Project   string
	// Broker and Group are what the messaging diagnostics need.
	Broker string
	Group  string
}

type ProfilingConfig struct {
	// Addr is the pprof listener. Empty — the default — means no profiling
	// listener at all: /debug/pprof hands out heap dumps and the process
	// command line, so it is opt-in and belongs on a loopback or an internal
	// address, never beside the public API.
	Addr string

	// SelfInterval is how often the API profiles itself into its own
	// profile store: a CPU profile of SelfDuration, then a heap and a
	// goroutine snapshot. Zero turns it off. It is on by default because the
	// profiling page is otherwise empty until somebody wires a profiler into
	// an application, and the API is the one process HELIOS can always
	// profile without asking anybody.
	SelfInterval time.Duration
	SelfDuration time.Duration
	// SelfService is the service name the API's own profiles are filed under.
	SelfService string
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
	// a service named `helios`. Off by default since 2026-09-30: HELIOS is for
	// the applications it is pointed at, and its own row in their service
	// list, map and SLO pages was noise to every user who had not asked for
	// it. The same counters are logged as `pipeline stats` every thirty
	// seconds either way.
	SelfMetricsEnabled bool
	// SelfMetricsEnvironment labels those points. It is separate from the
	// instance's default environment because the collector is infrastructure:
	// an operator watching production usually wants HELIOS itself in the same
	// view, and an operator who does not can move it here without moving
	// everything else.
	SelfMetricsEnvironment string

	// AutoProvision gives a service the default objective and alert rules of
	// internal/provision the first time it is seen. On by default: an instance
	// that watches nothing until somebody writes a rule is silent in exactly
	// the week a new service is most likely to break. Turning it off provisions
	// nothing and leaves what was already written in place.
	AutoProvision bool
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
			MaxOpenConns: l.int("HELIOS_CLICKHOUSE_MAX_CONNS", 16),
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
		API: APIConfig{
			Addr:            l.str("HELIOS_API_ADDR", ":8080"),
			ReadTimeout:     l.dur("HELIOS_API_READ_TIMEOUT", 15*time.Second),
			WriteTimeout:    l.dur("HELIOS_API_WRITE_TIMEOUT", 60*time.Second),
			ShutdownTimeout: l.dur("HELIOS_API_SHUTDOWN_TIMEOUT", 15*time.Second),
			CORSOrigins:     l.list("HELIOS_API_CORS_ORIGINS", []string{"http://localhost:5173"}),
			TrustedProxies:  l.prefixes("HELIOS_API_TRUSTED_PROXIES"),
		},
		Console: ConsoleConfig{
			Addr: l.str("HELIOS_CONSOLE_ADDR", ":8081"),
		},
		Profiling: ProfilingConfig{
			Addr: l.str("HELIOS_PPROF_ADDR", ""),
			// Off by default since the console's Profiles page was removed:
			// ten seconds of CPU profiling every minute, written to ClickHouse
			// for a page nobody can open, is cost with no reader.
			SelfInterval: l.dur("HELIOS_SELF_PROFILE_INTERVAL", 0),
			SelfDuration: l.dur("HELIOS_SELF_PROFILE_DURATION", 10*time.Second),
			SelfService:  l.str("HELIOS_SELF_PROFILE_SERVICE", "helios-api"),
		},
		Collector: CollectorConfig{
			OTLPGRPCAddr:        l.str("HELIOS_OTLP_GRPC_ADDR", ":4317"),
			OTLPHTTPAddr:        l.str("HELIOS_OTLP_HTTP_ADDR", ":4318"),
			RingBufferSize:      l.int("HELIOS_RING_BUFFER_SIZE", 65536),
			WALDir:              l.str("HELIOS_WAL_DIR", "./data/wal"),
			WALMaxBytes:         l.int64("HELIOS_WAL_MAX_BYTES", 2<<30),
			BatchMaxSpans:       l.int("HELIOS_BATCH_MAX_SPANS", 10000),
			BatchMaxDelay:       l.dur("HELIOS_BATCH_MAX_DELAY", time.Second),
			LogsEnabled:         l.boolean("HELIOS_LOGS_ENABLED", true),
			MetricsEnabled:      l.boolean("HELIOS_METRICS_ENABLED", true),
			TraceAssemblyWindow: l.dur("HELIOS_TRACE_ASSEMBLY_WINDOW", 10*time.Second),
			SamplingProbability: l.float("HELIOS_SAMPLING_PROBABILITY", 0.10),
			PerServiceRateLimit: l.int("HELIOS_PER_SERVICE_RATE_LIMIT", 500),
			SamplingEnabled:     l.boolean("HELIOS_SAMPLING_ENABLED", false),
			SamplingMaxTraces:   l.int("HELIOS_SAMPLING_MAX_TRACES", 10000),

			SelfMetricsEnabled:     l.boolean("HELIOS_SELF_METRICS_ENABLED", false),
			AutoProvision:          l.boolean("HELIOS_AUTO_PROVISION", true),
			SelfMetricsEnvironment: l.str("HELIOS_SELF_METRICS_ENVIRONMENT", "production"),

			ServiceGraphWindow:     l.dur("HELIOS_SERVICE_GRAPH_WINDOW", 10*time.Second),
			ServiceGraphMaxPending: l.int("HELIOS_SERVICE_GRAPH_MAX_PENDING", 50000),
		},
		Report: ReportConfig{
			Channels: l.list("HELIOS_REPORT_CHANNELS", nil),
			Schedule: l.str("HELIOS_REPORT_SCHEDULE", "mon 09:00"),
			Timezone: l.str("HELIOS_REPORT_TIMEZONE", "UTC"),
		},
		Deploy: DeployConfig{
			Channels:     l.list("HELIOS_DEPLOY_CHANNELS", nil),
			VerdictDelay: l.dur("HELIOS_DEPLOY_VERDICT_DELAY", 15*time.Minute),
		},
		Business: BusinessConfig{
			ValueAttributes: l.list("HELIOS_BUSINESS_VALUE_ATTRIBUTES", nil),
			UserAttributes:  l.list("HELIOS_BUSINESS_USER_ATTRIBUTES", nil),
		},
		Actions: ActionsConfig{
			WebhookURL:    l.str("HELIOS_ACTIONS_WEBHOOK_URL", ""),
			WebhookSecret: l.str("HELIOS_ACTIONS_WEBHOOK_SECRET", ""),
		},
		Diagnostics: DiagnosticsConfig{
			// Docker by default because that is what `make up` produces, and a
			// wrong-platform command is a paste that fails rather than a paste
			// that does damage.
			Platform:  l.str("HELIOS_DIAGNOSTICS_PLATFORM", "docker"),
			Namespace: l.str("HELIOS_DIAGNOSTICS_NAMESPACE", ""),
			Project:   l.str("HELIOS_DIAGNOSTICS_PROJECT", ""),
			Broker:    l.str("HELIOS_DIAGNOSTICS_BROKER", ""),
			Group:     l.str("HELIOS_DIAGNOSTICS_CONSUMER_GROUP", ""),
		},
		Auth: AuthConfig{
			Enabled:            l.boolean("HELIOS_AUTH_ENABLED", true),
			SessionTTL:         l.dur("HELIOS_SESSION_TTL", 720*time.Hour),
			SessionIdleTimeout: l.dur("HELIOS_SESSION_IDLE_TIMEOUT", 24*time.Hour),
			CookieSecure:       l.boolean("HELIOS_SESSION_COOKIE_SECURE", false),
			// 64 MiB, three passes, four lanes: about 60ms on this host, which
			// is slow enough to matter to an attacker and fast enough that a
			// login does not feel broken.
			Argon2MemoryKiB:   l.uint32("HELIOS_ARGON2_MEMORY_KIB", 65536),
			Argon2Time:        l.uint32("HELIOS_ARGON2_TIME", 3),
			Argon2Parallelism: l.uint8("HELIOS_ARGON2_PARALLELISM", 4),
			LoginMaxAttempts:  l.int("HELIOS_LOGIN_MAX_ATTEMPTS", 5),
			LoginLockout:      l.dur("HELIOS_LOGIN_LOCKOUT", 15*time.Minute),
			BootstrapEmail:    l.str("HELIOS_BOOTSTRAP_EMAIL", ""),
			BootstrapPassword: l.str("HELIOS_BOOTSTRAP_PASSWORD", ""),
			IngestRequireKey:  l.boolean("HELIOS_INGEST_REQUIRE_KEY", false),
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
	if c.Actions.WebhookURL != "" {
		if u, err := url.Parse(c.Actions.WebhookURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			problems = append(problems, "HELIOS_ACTIONS_WEBHOOK_URL must be an http or https URL")
		}
	}
	switch c.Diagnostics.Platform {
	case "", "docker", "kubernetes":
	default:
		problems = append(problems,
			"HELIOS_DIAGNOSTICS_PLATFORM must be docker, kubernetes, or empty")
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
	if c.Collector.SamplingEnabled && c.Collector.SamplingMaxTraces <= 0 {
		problems = append(problems, "HELIOS_SAMPLING_MAX_TRACES must be positive when sampling is on")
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
		problems = append(problems, "HELIOS_SESSION_TTL must be positive")
	}
	if a.SessionIdleTimeout <= 0 {
		problems = append(problems, "HELIOS_SESSION_IDLE_TIMEOUT must be positive")
	}
	if a.SessionIdleTimeout > a.SessionTTL {
		problems = append(problems,
			"HELIOS_SESSION_IDLE_TIMEOUT must not exceed HELIOS_SESSION_TTL; an idle window past the absolute one never fires")
	}
	// Below 8 MiB Argon2id stops being memory-hard, which is the whole reason
	// it was chosen over a plain hash.
	if a.Argon2MemoryKiB < 8192 {
		problems = append(problems, "HELIOS_ARGON2_MEMORY_KIB must be at least 8192")
	}
	if a.Argon2Time < 1 {
		problems = append(problems, "HELIOS_ARGON2_TIME must be at least 1")
	}
	if a.Argon2Parallelism < 1 {
		problems = append(problems, "HELIOS_ARGON2_PARALLELISM must be at least 1")
	}
	if a.LoginMaxAttempts < 1 {
		problems = append(problems, "HELIOS_LOGIN_MAX_ATTEMPTS must be at least 1")
	}
	if a.LoginLockout < 0 {
		problems = append(problems, "HELIOS_LOGIN_LOCKOUT must not be negative")
	}
	if a.BootstrapEmail != "" && a.BootstrapPassword == "" {
		problems = append(problems,
			"HELIOS_BOOTSTRAP_EMAIL was set without HELIOS_BOOTSTRAP_PASSWORD; the first owner cannot be created without one")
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
