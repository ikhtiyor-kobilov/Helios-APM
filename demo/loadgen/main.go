// Command helios-loadgen drives traffic through the demo topology.
//
// The traffic shape matters as much as its volume: a flat, uniform load
// produces a flat baseline, and a flat baseline cannot demonstrate seasonal
// anomaly detection. This generator varies rate on a daily cycle compressed
// into minutes, so the baseline learner has something to learn.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"math/rand"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/helios-io/helios/internal/telemetry"
)

type route struct {
	Method string
	Path   string
	Weight int
}

// routes is the request mix. Browsing outnumbers checking out, as it does in
// any real storefront.
var routes = []route{
	{Method: http.MethodGet, Path: "/api/products", Weight: 7},
	{Method: http.MethodPost, Path: "/api/checkout", Weight: 3},
}

type config struct {
	Target      string
	RPS         float64
	Concurrency int
	CycleLength time.Duration
	// CycleDepth is how far the rate swings, 0 to 1. At 0.6 the quiet part of
	// the cycle runs at 40% of RPS and the busy part at 160%.
	CycleDepth float64
	Duration   time.Duration
}

func main() {
	logger := telemetry.NewLogger(os.Getenv("HELIOS_LOG_LEVEL"), os.Getenv("HELIOS_LOG_FORMAT"))
	slog.SetDefault(logger)

	cfg, err := loadConfig()
	if err != nil {
		logger.Error("bad configuration", "error", err)
		os.Exit(1)
	}

	if err := run(cfg, logger); err != nil {
		logger.Error("loadgen stopped", "error", err)
		os.Exit(1)
	}
}

func loadConfig() (config, error) {
	cfg := config{
		Target:      envOr("HELIOS_LOADGEN_TARGET", "http://edge-gateway:8080"),
		Concurrency: 8,
		RPS:         12,
		CycleLength: 20 * time.Minute,
		CycleDepth:  0.6,
	}

	var err error
	if cfg.RPS, err = envFloat("HELIOS_LOADGEN_RPS", cfg.RPS); err != nil {
		return cfg, err
	}
	if cfg.CycleDepth, err = envFloat("HELIOS_LOADGEN_CYCLE_DEPTH", cfg.CycleDepth); err != nil {
		return cfg, err
	}
	if cfg.Concurrency, err = envInt("HELIOS_LOADGEN_CONCURRENCY", cfg.Concurrency); err != nil {
		return cfg, err
	}
	if cfg.CycleLength, err = envDuration("HELIOS_LOADGEN_CYCLE", cfg.CycleLength); err != nil {
		return cfg, err
	}
	if cfg.Duration, err = envDuration("HELIOS_LOADGEN_DURATION", 0); err != nil {
		return cfg, err
	}

	if cfg.RPS <= 0 {
		return cfg, errors.New("HELIOS_LOADGEN_RPS must be positive")
	}
	if cfg.Concurrency <= 0 {
		return cfg, errors.New("HELIOS_LOADGEN_CONCURRENCY must be positive")
	}
	if cfg.CycleDepth < 0 || cfg.CycleDepth >= 1 {
		return cfg, errors.New("HELIOS_LOADGEN_CYCLE_DEPTH must be in [0, 1)")
	}
	return cfg, nil
}

func run(cfg config, logger *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if cfg.Duration > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, cfg.Duration)
		defer cancel()
	}

	if err := waitForTarget(ctx, cfg.Target, logger); err != nil {
		return err
	}

	logger.Info("loadgen starting",
		"target", cfg.Target, "rps", cfg.RPS,
		"concurrency", cfg.Concurrency, "cycle", cfg.CycleLength)

	client := &http.Client{
		Transport: &http.Transport{
			MaxIdleConns:        128,
			MaxIdleConnsPerHost: 64,
			IdleConnTimeout:     60 * time.Second,
		},
		Timeout: 15 * time.Second,
	}

	var sent, failed atomic.Uint64
	work := make(chan route, cfg.Concurrency*2)

	var workers sync.WaitGroup
	workers.Add(cfg.Concurrency)
	for i := 0; i < cfg.Concurrency; i++ {
		go func() {
			defer workers.Done()
			for r := range work {
				if err := send(ctx, client, cfg.Target, r); err != nil {
					failed.Add(1)
					continue
				}
				sent.Add(1)
			}
		}()
	}

	go reportLoop(ctx, &sent, &failed, logger)

	start := time.Now()
	ticker := time.NewTicker(scheduleInterval(cfg, start))
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			close(work)
			workers.Wait()
			logger.Info("loadgen finished", "sent", sent.Load(), "failed", failed.Load())
			return nil

		case <-ticker.C:
			select {
			case work <- pickRoute():
			default:
				// Workers are saturated. Skipping keeps the generator honest:
				// queueing here would report a request rate it is not achieving.
			}
			ticker.Reset(scheduleInterval(cfg, start))
		}
	}
}

// scheduleInterval returns the gap before the next request, following a smooth
// daily-shaped cycle plus a little randomness so arrivals are not a metronome.
func scheduleInterval(cfg config, start time.Time) time.Duration {
	rps := cfg.RPS
	if cfg.CycleDepth > 0 && cfg.CycleLength > 0 {
		phase := math.Mod(time.Since(start).Seconds(), cfg.CycleLength.Seconds()) /
			cfg.CycleLength.Seconds()
		rps *= 1 + cfg.CycleDepth*math.Sin(2*math.Pi*phase)
	}
	if rps < 0.2 {
		rps = 0.2
	}

	mean := float64(time.Second) / rps
	// Exponential inter-arrival times give a Poisson process, which is what
	// real request arrivals look like.
	return time.Duration(mean * -math.Log(1-rand.Float64()))
}

func pickRoute() route {
	total := 0
	for _, r := range routes {
		total += r.Weight
	}
	n := rand.Intn(total)
	for _, r := range routes {
		if n < r.Weight {
			return r
		}
		n -= r.Weight
	}
	return routes[0]
}

func send(ctx context.Context, client *http.Client, target string, r route) error {
	req, err := http.NewRequestWithContext(ctx, r.Method, target+r.Path, nil)
	if err != nil {
		return err
	}

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)

	if resp.StatusCode >= 500 {
		// Expected during chaos scenarios: this is the signal, not a defect.
		return fmt.Errorf("status %d", resp.StatusCode)
	}
	return nil
}

func waitForTarget(ctx context.Context, target string, logger *slog.Logger) error {
	client := &http.Client{Timeout: 3 * time.Second}

	for attempt := 1; attempt <= 60; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target+"/health", nil)
		if err != nil {
			return err
		}
		resp, err := client.Do(req)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode < 500 {
				return nil
			}
		}
		logger.Debug("target not ready", "attempt", attempt, "target", target)

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	return fmt.Errorf("%s never became ready", target)
}

func reportLoop(ctx context.Context, sent, failed *atomic.Uint64, logger *slog.Logger) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	var lastSent, lastFailed uint64
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s, f := sent.Load(), failed.Load()
			logger.Info("loadgen",
				"sent", s, "failed", f,
				"rps", float64(s-lastSent)/30.0,
				"error_rate", errorRate(s-lastSent, f-lastFailed))
			lastSent, lastFailed = s, f
		}
	}
}

func errorRate(ok, failed uint64) float64 {
	total := ok + failed
	if total == 0 {
		return 0
	}
	return float64(failed) / float64(total)
}

func envOr(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return fallback
}

func envFloat(key string, fallback float64) (float64, error) {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return fallback, nil
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return fallback, fmt.Errorf("%s=%q is not a number", key, v)
	}
	return f, nil
}

func envInt(key string, fallback int) (int, error) {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return fallback, fmt.Errorf("%s=%q is not an integer", key, v)
	}
	return n, nil
}

func envDuration(key string, fallback time.Duration) (time.Duration, error) {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return fallback, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return fallback, fmt.Errorf("%s=%q is not a duration", key, v)
	}
	return d, nil
}
