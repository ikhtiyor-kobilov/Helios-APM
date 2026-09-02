package main

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
)

// serviceConfig is one demo service's runtime settings.
type serviceConfig struct {
	Role         Role
	Version      string
	InstanceID   string
	Environment  string
	ListenAddr   string
	OTLPEndpoint string
	PostgresDSN  string
	// PostgresMaxConns bounds one service's pool. Six services share one small
	// Postgres, so an unbounded pool per service would exhaust max_connections.
	PostgresMaxConns int
	RedisAddr        string
	RedisPassword    string
	RedisDB          int
	// Peers maps a logical service name to its base URL. Docker Compose
	// resolves the service names, so the defaults work unchanged there.
	Peers map[string]string
}

func loadServiceConfig() (serviceConfig, error) {
	roleName := os.Getenv("HELIOS_DEMO_ROLE")
	if roleName == "" {
		return serviceConfig{}, fmt.Errorf("HELIOS_DEMO_ROLE is required; known roles are %v", roleNames())
	}

	role, err := roleByName(roleName)
	if err != nil {
		return serviceConfig{}, err
	}

	cfg := serviceConfig{
		Role:         role,
		Version:      envOr("HELIOS_DEMO_VERSION", role.Version),
		InstanceID:   envOr("HELIOS_DEMO_INSTANCE_ID", defaultInstanceID(role.Name)),
		Environment:  envOr("HELIOS_DEMO_ENVIRONMENT", "production"),
		ListenAddr:   envOr("HELIOS_DEMO_LISTEN_ADDR", ":8080"),
		OTLPEndpoint: envOr("HELIOS_DEMO_OTLP_ENDPOINT", "http://helios-collector:4318"),
		PostgresDSN:  envOr("HELIOS_DEMO_POSTGRES_DSN", "postgres://helios:helios_dev@helios-postgres:5432/demo?sslmode=disable"),
		RedisAddr:    envOr("HELIOS_DEMO_REDIS_ADDR", "helios-redis:6379"),
		// Empty means no AUTH, which is what an unconfigured Redis expects.
		RedisPassword: os.Getenv("HELIOS_DEMO_REDIS_PASSWORD"),
		Peers:         map[string]string{},
	}

	redisDB, err := strconv.Atoi(envOr("HELIOS_DEMO_REDIS_DB", "1"))
	if err != nil {
		return serviceConfig{}, fmt.Errorf("HELIOS_DEMO_REDIS_DB is not a number: %w", err)
	}
	cfg.RedisDB = redisDB

	maxConns, err := strconv.Atoi(envOr("HELIOS_DEMO_POSTGRES_MAX_CONNS", "4"))
	if err != nil {
		return serviceConfig{}, fmt.Errorf("HELIOS_DEMO_POSTGRES_MAX_CONNS is not a number: %w", err)
	}
	if maxConns <= 0 {
		return serviceConfig{}, errors.New("HELIOS_DEMO_POSTGRES_MAX_CONNS must be positive")
	}
	cfg.PostgresMaxConns = maxConns

	// Every service the role talks to needs an address. Resolve it from the
	// environment, falling back to the Compose service name.
	for _, endpoint := range role.Endpoints {
		for _, call := range endpoint.Calls {
			if _, ok := cfg.Peers[call.Service]; ok {
				continue
			}
			key := "HELIOS_DEMO_PEER_" + strings.ToUpper(strings.ReplaceAll(call.Service, "-", "_"))
			base := envOr(key, "http://"+call.Service+":8080")
			if _, err := url.ParseRequestURI(base); err != nil {
				return serviceConfig{}, fmt.Errorf("%s=%q is not a URL: %w", key, base, err)
			}
			cfg.Peers[call.Service] = strings.TrimRight(base, "/")
		}
	}

	return cfg, nil
}

// needsPostgres reports whether this role runs any query, so a service with no
// database work does not open a pool it will never use.
func (c serviceConfig) needsPostgres() bool {
	for _, e := range c.Role.Endpoints {
		if len(e.Queries) > 0 {
			return true
		}
	}
	return false
}

func (c serviceConfig) needsRedis() bool {
	for _, e := range c.Role.Endpoints {
		if len(e.CacheOps) > 0 {
			return true
		}
	}
	return false
}

func envOr(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return fallback
}

func defaultInstanceID(role string) string {
	host, err := os.Hostname()
	if err != nil || host == "" {
		return role + "-0"
	}
	return host
}
