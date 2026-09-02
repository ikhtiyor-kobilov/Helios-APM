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

func TestLoad_ConsoleListensOnItsOwnPortByDefault(t *testing.T) {
	cfg, err := Load(func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if !cfg.Console.Enabled() {
		t.Fatal("the console is disabled by default")
	}
	if cfg.Console.Addr == cfg.API.Addr {
		t.Errorf("console and API share the address %q", cfg.Console.Addr)
	}
}

func TestLoad_ConsoleCanBeDisabled(t *testing.T) {
	cfg, err := Load(lookupFrom(map[string]string{"HELIOS_CONSOLE_ADDR": ""}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Console.Enabled() {
		t.Error("an empty HELIOS_CONSOLE_ADDR still enabled the console")
	}
}

func TestLoad_RejectsConsoleAndAPIOnOneAddress(t *testing.T) {
	_, err := Load(lookupFrom(map[string]string{
		"HELIOS_API_ADDR":     ":8080",
		"HELIOS_CONSOLE_ADDR": ":8080",
	}))
	if err == nil {
		t.Fatal("Load accepted the same address for the API and the console")
	}
	if !strings.Contains(err.Error(), "HELIOS_CONSOLE_ADDR") {
		t.Errorf("error does not name the offending setting: %v", err)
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
		{"HELIOS_PPROF_ADDR": ":8081"},
		{"HELIOS_PPROF_ADDR": ":4318"},
	} {
		if _, err := Load(lookupFrom(env)); err == nil {
			t.Errorf("%v was accepted: the profiles would share a public port", env)
		}
	}
}
