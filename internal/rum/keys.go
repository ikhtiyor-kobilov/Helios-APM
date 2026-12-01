package rum

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// AppSource lists the apps. The Postgres store implements it.
type AppSource interface {
	RUMApps(ctx context.Context) ([]App, error)
}

// Keys is the collector's view of the apps, by public key. It is read on
// every RUM request, so it is a map in memory refreshed in the background,
// never a query per request: a page with a hundred thousand visitors must not
// become a hundred thousand control-plane lookups.
//
// When the control plane stops answering, the last list it gave stays in
// force: the browsers sending now are the same browsers that were sending a
// minute ago. Before any list was ever read, a key cannot be checked, and the
// door answers 503 so the sender keeps its data and retries.
type Keys struct {
	source AppSource
	every  time.Duration
	logger *slog.Logger

	mu     sync.RWMutex
	byKey  map[string]App
	loaded bool
}

// NewKeys builds the cache. Run starts its refresh loop.
func NewKeys(source AppSource, every time.Duration, logger *slog.Logger) *Keys {
	if every <= 0 {
		every = 30 * time.Second
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Keys{source: source, every: every, logger: logger, byKey: map[string]App{}}
}

// Lookup returns the app a key belongs to. loaded is false while no list has
// been read yet, which is "cannot tell", not "unknown key".
func (k *Keys) Lookup(key string) (app App, found, loaded bool) {
	k.mu.RLock()
	defer k.mu.RUnlock()
	app, found = k.byKey[key]
	return app, found, k.loaded
}

// Refresh reads the list once.
func (k *Keys) Refresh(ctx context.Context) error {
	apps, err := k.source.RUMApps(ctx)
	if err != nil {
		return err
	}
	byKey := make(map[string]App, len(apps))
	for _, app := range apps {
		byKey[app.PublicKey] = app
	}
	k.mu.Lock()
	k.byKey, k.loaded = byKey, true
	k.mu.Unlock()
	return nil
}

// Run refreshes until ctx ends. A failed read is logged once per change of
// state, not every 30 seconds for the length of an outage.
func (k *Keys) Run(ctx context.Context) {
	failing := false
	refresh := func() {
		readCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if err := k.Refresh(readCtx); err != nil {
			if !failing && ctx.Err() == nil {
				k.logger.Warn("RUM apps could not be read; the last list read stays in force", "error", err)
			}
			failing = true
			return
		}
		if failing {
			k.logger.Info("RUM apps are read again")
		}
		failing = false
	}
	refresh()
	ticker := time.NewTicker(k.every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			refresh()
		}
	}
}

// rateLimiter is a token bucket per app. A RUM key is public, so this is what
// bounds what one leaked into a script loop can cost: the rate a busy real
// site needs (agents batch every few seconds per visitor) is far below it per
// collector, and a burst covers a page-hide flush of many tabs at once.
type rateLimiter struct {
	mu      sync.Mutex
	rate    float64
	burst   float64
	buckets map[int64]*tokenBucket
}

type tokenBucket struct {
	tokens float64
	last   time.Time
}

func newRateLimiter(rate, burst float64) *rateLimiter {
	return &rateLimiter{rate: rate, burst: burst, buckets: map[int64]*tokenBucket{}}
}

func (l *rateLimiter) allow(app int64, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.buckets[app]
	if !ok {
		b = &tokenBucket{tokens: l.burst, last: now}
		l.buckets[app] = b
	}
	b.tokens += now.Sub(b.last).Seconds() * l.rate
	if b.tokens > l.burst {
		b.tokens = l.burst
	}
	b.last = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}
