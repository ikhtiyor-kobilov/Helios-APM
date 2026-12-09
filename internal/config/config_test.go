package config

import (
	"strings"
	"testing"
	"time"
)

func TestLoad_DefaultsAreUsable(t *testing.T) {
	cfg, err := Load(func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if cfg.ClickHouse.Addr == "" {
		t.Error("ClickHouse.Addr default is empty")
	}
	if cfg.ClickHouse.Database != "helios" {
		t.Errorf("ClickHouse.Database = %q, want helios", cfg.ClickHouse.Database)
	}
	if cfg.Collector.OTLPGRPCAddr == "" || cfg.Collector.OTLPHTTPAddr == "" {
		t.Error("OTLP listen addresses have no defaults")
	}
	if cfg.Collector.BatchMaxSpans <= 0 {
		t.Error("BatchMaxSpans default must be positive")
	}
	if cfg.Collector.ServiceGraphWindow <= 0 {
		t.Error("ServiceGraphWindow default must be positive")
	}
	if cfg.Collector.ServiceGraphMaxPending <= 0 {
		t.Error("ServiceGraphMaxPending default must be positive")
	}
}

func TestLoad_EnvOverridesDefaults(t *testing.T) {
	env := map[string]string{
		"HELIOS_CLICKHOUSE_ADDR":     "ch.internal:9000",
		"HELIOS_CLICKHOUSE_DATABASE": "custom",
		"HELIOS_API_ADDR":            ":9999",
		"HELIOS_BATCH_MAX_SPANS":     "5000",
		"HELIOS_BATCH_MAX_DELAY":     "250ms",

		"HELIOS_SERVICE_GRAPH_WINDOW":      "30s",
		"HELIOS_SERVICE_GRAPH_MAX_PENDING": "1234",
	}
	cfg, err := Load(lookupFrom(env))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if cfg.ClickHouse.Addr != "ch.internal:9000" {
		t.Errorf("Addr = %q", cfg.ClickHouse.Addr)
	}
	if cfg.ClickHouse.Database != "custom" {
		t.Errorf("Database = %q", cfg.ClickHouse.Database)
	}
	if cfg.API.Addr != ":9999" {
		t.Errorf("API.Addr = %q", cfg.API.Addr)
	}
	if cfg.Collector.BatchMaxSpans != 5000 {
		t.Errorf("BatchMaxSpans = %d", cfg.Collector.BatchMaxSpans)
	}
	if cfg.Collector.BatchMaxDelay != 250*time.Millisecond {
		t.Errorf("BatchMaxDelay = %v", cfg.Collector.BatchMaxDelay)
	}
	if cfg.Collector.ServiceGraphWindow != 30*time.Second {
		t.Errorf("ServiceGraphWindow = %v", cfg.Collector.ServiceGraphWindow)
	}
	if cfg.Collector.ServiceGraphMaxPending != 1234 {
		t.Errorf("ServiceGraphMaxPending = %d", cfg.Collector.ServiceGraphMaxPending)
	}
}

func TestLoad_RejectsMalformedValues(t *testing.T) {
	tests := map[string]map[string]string{
		"non-numeric int":   {"HELIOS_BATCH_MAX_SPANS": "many"},
		"bad duration":      {"HELIOS_BATCH_MAX_DELAY": "soon"},
		"non-numeric float": {"HELIOS_SAMPLING_PROBABILITY": "half"},
	}
	for name, env := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := Load(lookupFrom(env)); err == nil {
				t.Error("Load succeeded on a malformed value, want error")
			}
		})
	}
}

func TestLoad_ValidatesRanges(t *testing.T) {
	tests := map[string]map[string]string{
		"negative buffer":           {"HELIOS_RING_BUFFER_SIZE": "-1"},
		"zero batch size":           {"HELIOS_BATCH_MAX_SPANS": "0"},
		"probability above one":     {"HELIOS_SAMPLING_PROBABILITY": "1.5"},
		"probability below zero":    {"HELIOS_SAMPLING_PROBABILITY": "-0.1"},
		"empty clickhouse database": {"HELIOS_CLICKHOUSE_DATABASE": ""},
		"zero graph window":         {"HELIOS_SERVICE_GRAPH_WINDOW": "0s"},
		"zero graph max pending":    {"HELIOS_SERVICE_GRAPH_MAX_PENDING": "0"},
	}
	for name, env := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := Load(lookupFrom(env)); err == nil {
				t.Error("Load succeeded on an out-of-range value, want error")
			}
		})
	}
}

func TestPostgresConfig_DSN_EscapesCredentials(t *testing.T) {
	cfg, err := Load(lookupFrom(map[string]string{
		"HELIOS_POSTGRES_USER":     "he/lios",
		"HELIOS_POSTGRES_PASSWORD": "p@ss word",
		"HELIOS_POSTGRES_HOST":     "db",
		"HELIOS_POSTGRES_PORT":     "15432",
		"HELIOS_POSTGRES_DATABASE": "helios",
	}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	dsn := cfg.Postgres.DSN()
	// A raw '@' or space in the userinfo would make the DSN unparseable.
	if want := "he%2Flios"; !contains(dsn, want) {
		t.Errorf("DSN = %q, want escaped user %q", dsn, want)
	}
	if contains(dsn, "p@ss word") {
		t.Errorf("DSN = %q, password was not escaped", dsn)
	}
}

func lookupFrom(env map[string]string) LookupFunc {
	return func(key string) (string, bool) {
		v, ok := env[key]
		return v, ok
	}
}

func contains(haystack, needle string) bool {
	return len(needle) > 0 && len(haystack) >= len(needle) &&
		func() bool {
			for i := 0; i+len(needle) <= len(haystack); i++ {
				if haystack[i:i+len(needle)] == needle {
					return true
				}
			}
			return false
		}()
}

// The console moved to an image of its own. A deployment that still sets the
// old listener must hear that it does nothing, rather than wonder why the
// port it names never opens.
func TestLoad_NamesTheRetiredConsoleListener(t *testing.T) {
	cfg, err := Load(lookupFrom(map[string]string{"HELIOS_CONSOLE_ADDR": ":8081"}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(cfg.Retired) != 1 || !strings.Contains(cfg.Retired[0], "HELIOS_CONSOLE_ADDR") {
		t.Errorf("Retired = %q, want the one entry naming HELIOS_CONSOLE_ADDR", cfg.Retired)
	}
}

func TestLoad_RetiredIsEmptyWhenNothingRetiredIsSet(t *testing.T) {
	for name, env := range map[string]map[string]string{
		"unset": {},
		// An empty value is how compose files written for the old layout
		// disabled the listener; it asks for nothing, so there is nothing to say.
		"empty": {"HELIOS_CONSOLE_ADDR": ""},
	} {
		cfg, err := Load(lookupFrom(env))
		if err != nil {
			t.Fatalf("%s: Load: %v", name, err)
		}
		if len(cfg.Retired) != 0 {
			t.Errorf("%s: Retired = %q, want none", name, cfg.Retired)
		}
	}
}

func TestLoad_ProfilingIsOffByDefault(t *testing.T) {
	cfg, err := Load(func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Profiling.Enabled() {
		t.Fatalf("profiling is on by default, at %q", cfg.Profiling.Addr)
	}
}

func TestLoad_ProfilingAddressIsTakenFromTheEnvironment(t *testing.T) {
	cfg, err := Load(lookupFrom(map[string]string{"HELIOS_PPROF_ADDR": "127.0.0.1:6060"}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !cfg.Profiling.Enabled() || cfg.Profiling.Addr != "127.0.0.1:6060" {
		t.Fatalf("Profiling.Addr = %q", cfg.Profiling.Addr)
	}
}

func TestLoad_RejectsProfilingOnAPublicListener(t *testing.T) {
	for _, env := range []map[string]string{
		{"HELIOS_PPROF_ADDR": ":8080"},
		{"HELIOS_PPROF_ADDR": ":4318"},
	} {
		if _, err := Load(lookupFrom(env)); err == nil {
			t.Errorf("%v was accepted: the profiles would share a public port", env)
		}
	}
}

func TestLoad_AuthDefaults(t *testing.T) {
	cfg, err := Load(func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !cfg.Auth.Enabled {
		t.Error("auth should be enabled by default: an open API is not a safe default")
	}
	if cfg.Auth.SessionTTL != 720*time.Hour {
		t.Errorf("SessionTTL = %s, want 720h", cfg.Auth.SessionTTL)
	}
	if cfg.Auth.SessionIdleTimeout != 24*time.Hour {
		t.Errorf("SessionIdleTimeout = %s, want 24h", cfg.Auth.SessionIdleTimeout)
	}
	if cfg.Auth.CookieSecure {
		t.Error("CookieSecure defaults off: the stack is routinely reached over plain HTTP")
	}
	if cfg.Auth.Argon2MemoryKiB != 65536 || cfg.Auth.Argon2Time != 3 || cfg.Auth.Argon2Parallelism != 4 {
		t.Errorf("argon2 params = %d/%d/%d, want 65536/3/4",
			cfg.Auth.Argon2MemoryKiB, cfg.Auth.Argon2Time, cfg.Auth.Argon2Parallelism)
	}
	if cfg.Auth.LoginMaxAttempts != 5 || cfg.Auth.LoginLockout != 15*time.Minute {
		t.Errorf("lockout = %d/%s, want 5/15m", cfg.Auth.LoginMaxAttempts, cfg.Auth.LoginLockout)
	}
	if cfg.Auth.IngestRequireKey {
		t.Error("IngestRequireKey defaults off so an upgrade does not break a running collector")
	}
}

func TestLoad_AuthOverrides(t *testing.T) {
	env := map[string]string{
		"HELIOS_AUTH_ENABLED":          "false",
		"HELIOS_SESSION_TTL":           "48h",
		"HELIOS_SESSION_IDLE_TIMEOUT":  "1h",
		"HELIOS_SESSION_COOKIE_SECURE": "true",
		"HELIOS_ARGON2_MEMORY_KIB":     "32768",
		"HELIOS_ARGON2_TIME":           "2",
		"HELIOS_ARGON2_PARALLELISM":    "2",
		"HELIOS_LOGIN_MAX_ATTEMPTS":    "3",
		"HELIOS_LOGIN_LOCKOUT":         "5m",
		"HELIOS_BOOTSTRAP_EMAIL":       "owner@example.com",
		"HELIOS_BOOTSTRAP_PASSWORD":    "correct horse battery staple",
		"HELIOS_INGEST_REQUIRE_KEY":    "true",
	}
	cfg, err := Load(func(k string) (string, bool) { v, ok := env[k]; return v, ok })
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Auth.Enabled {
		t.Error("HELIOS_AUTH_ENABLED=false should disable auth")
	}
	if cfg.Auth.SessionTTL != 48*time.Hour || cfg.Auth.SessionIdleTimeout != time.Hour {
		t.Errorf("ttl/idle = %s/%s", cfg.Auth.SessionTTL, cfg.Auth.SessionIdleTimeout)
	}
	if !cfg.Auth.CookieSecure || cfg.Auth.Argon2MemoryKiB != 32768 || cfg.Auth.Argon2Time != 2 ||
		cfg.Auth.Argon2Parallelism != 2 || cfg.Auth.LoginMaxAttempts != 3 || cfg.Auth.LoginLockout != 5*time.Minute {
		t.Error("overrides not applied")
	}
	if cfg.Auth.BootstrapEmail != "owner@example.com" || cfg.Auth.BootstrapPassword == "" {
		t.Errorf("bootstrap credentials not read: %q", cfg.Auth.BootstrapEmail)
	}
	if !cfg.Auth.IngestRequireKey {
		t.Error("HELIOS_INGEST_REQUIRE_KEY=true should be honoured")
	}
}

func TestLoad_AuthRejectsBadSettings(t *testing.T) {
	for name, env := range map[string]map[string]string{
		"idle longer than ttl":  {"HELIOS_SESSION_TTL": "1h", "HELIOS_SESSION_IDLE_TIMEOUT": "2h"},
		"zero ttl":              {"HELIOS_SESSION_TTL": "0s"},
		"argon2 memory too low": {"HELIOS_ARGON2_MEMORY_KIB": "1024"},
		"zero argon2 time":      {"HELIOS_ARGON2_TIME": "0"},
		"zero parallelism":      {"HELIOS_ARGON2_PARALLELISM": "0"},
		"zero login attempts":   {"HELIOS_LOGIN_MAX_ATTEMPTS": "0"},
		"unparseable bool":      {"HELIOS_AUTH_ENABLED": "yes please"},
	} {
		t.Run(name, func(t *testing.T) {
			e := env
			if _, err := Load(func(k string) (string, bool) { v, ok := e[k]; return v, ok }); err == nil {
				t.Fatal("bad auth configuration must stop the process at boot, not at the first login")
			}
		})
	}
}

// HELIOS watches the applications it is pointed at; its own pipeline counters
// appear as a service only when somebody asks for them.
func TestLoad_SelfMetricsAreOffByDefault(t *testing.T) {
	cfg, err := Load(func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Collector.SelfMetricsEnabled {
		t.Fatal("the collector reports itself as a service by default")
	}

	cfg, err = Load(lookupFrom(map[string]string{"HELIOS_SELF_METRICS_ENABLED": "true"}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !cfg.Collector.SelfMetricsEnabled {
		t.Fatal("HELIOS_SELF_METRICS_ENABLED=true was ignored")
	}
}

// A classic APM's default HTTP error range unless set; off turns it off; a
// range that is not one is refused rather than silently ignored.
func TestLoad_HTTPErrorStatus(t *testing.T) {
	load := func(v string) (Config, error) {
		return Load(func(k string) (string, bool) {
			if k == "HELIOS_ERROR_HTTP_STATUS" {
				return v, true
			}
			return "", false
		})
	}
	if cfg, err := load(""); err != nil || cfg.Collector.HTTPErrors.String() != "400-505" {
		t.Errorf("empty = %v, %v; want 400-505", cfg.Collector.HTTPErrors, err)
	}
	if cfg, err := load("off"); err != nil || cfg.Collector.HTTPErrors.String() != "off" {
		t.Errorf("off = %v, %v", cfg.Collector.HTTPErrors, err)
	}
	if _, err := load("4xx"); err == nil || !strings.Contains(err.Error(), "HELIOS_ERROR_HTTP_STATUS") {
		t.Errorf("4xx was accepted: %v", err)
	}
}
