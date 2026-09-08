package ingest

import (
	"sync"
	"time"

	"github.com/helios-io/helios/internal/auth"
)

// Per-key ingest quotas.
//
// The guard already refuses a bad key; this refuses a valid one that is sending
// more than it was allowed. The failure it removes is specific: one exporter in
// a debug loop fills the ring buffer, spills to the WAL and pushes every other
// service's spans out, and nothing on any screen says which key did it.
//
// Two limits, because they fail differently. A request rate catches the loop —
// thousands of tiny batches a second — and a byte rate catches the single
// enormous payload that a request count would wave through.
//
// The counters live in memory, per process. A distributed quota needs shared
// state and a decision about what to do when that state is unreachable, and
// "fail open" there would mean the quota silently stops existing during exactly
// the incident it was meant to contain. A single collector is what this
// deployment has; when that stops being true, this is the seam.

// Decision is what the limiter concluded about one request.
type Decision struct {
	// Allowed is false when the request must be refused.
	Allowed bool
	// Reason is the human half of the refusal, shown to the exporter and
	// stored as the ingest event's detail.
	Reason string
	// RetryAfter is how long the caller should wait. It is a whole number of
	// seconds by the time it reaches the header, because Retry-After has no
	// finer unit.
	RetryAfter time.Duration
}

var allowed = Decision{Allowed: true}

// Limiter enforces one quota per key prefix.
//
// Keyed by prefix rather than by key id because the prefix is what the ingest
// path already carries and what every count and log line is labelled with; two
// keys can never share one, since the prefix is the first bytes of the secret.
type Limiter struct {
	mu      sync.Mutex
	buckets map[string]*bucket
	now     func() time.Time
}

// bucket is one key's state: a token bucket for the rate, and a rolling window
// for the volume.
type bucket struct {
	// tokens is the request allowance, refilled at RPS per second and capped at
	// one second's worth. A larger burst would let a loop through in the first
	// moment, which is the moment that matters.
	tokens   float64
	lastFill time.Time

	// bytes is what has been accepted in the current minute, and windowStart is
	// when that minute began. A fixed window rather than a sliding one: the
	// worst case is twice the limit across a window boundary, and the
	// alternative is keeping a timestamp per request for a bound that is
	// approximate by design.
	bytes       int64
	windowStart time.Time

	// seen is when this bucket was last touched, so an idle key's state can be
	// dropped rather than accumulating one entry per key ever issued.
	seen time.Time
}

// NewLimiter returns an empty limiter.
func NewLimiter() *Limiter {
	return &Limiter{buckets: map[string]*bucket{}, now: time.Now}
}

// idleBucketTTL is how long a key's counters are kept after its last request.
// Two minutes outlives the byte window, so a key that goes quiet and comes back
// does not get a fresh minute's allowance the moment it pauses.
const idleBucketTTL = 2 * time.Minute

// Allow charges one request of size bytes against a key's quota.
//
// An unlimited quota short-circuits before any locking: the overwhelming
// majority of installations set no quota at all, and making them pay a mutex
// per ingest request to discover that would be the wrong trade.
func (l *Limiter) Allow(prefix string, quota auth.Quota, bytes int64) Decision {
	if l == nil || quota.Unlimited() || prefix == "" {
		return allowed
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	b, ok := l.buckets[prefix]
	if !ok {
		b = &bucket{tokens: float64(quota.RPS), lastFill: now, windowStart: now, seen: now}
		l.buckets[prefix] = b
		// After the new bucket is in the map and stamped: a sweep that ran
		// first would collect the arrival it was triggered by.
		l.sweep(now)
	}
	b.seen = now

	if quota.RPS > 0 {
		refill := now.Sub(b.lastFill).Seconds() * float64(quota.RPS)
		b.tokens = min(b.tokens+refill, float64(quota.RPS))
		b.lastFill = now
		if b.tokens < 1 {
			return Decision{
				Reason: "the key is over its request quota",
				// Long enough for one token to exist again. Below a second it
				// rounds to zero in the header, which reads as "retry now" and
				// produces exactly the loop the quota is refusing.
				RetryAfter: time.Second,
			}
		}
		b.tokens--
	}

	if quota.BytesPerMinute > 0 {
		if now.Sub(b.windowStart) >= time.Minute {
			b.windowStart = now
			b.bytes = 0
		}
		if b.bytes+bytes > quota.BytesPerMinute {
			// The request is refused rather than clipped: half a protobuf is
			// not a smaller batch, it is a corrupt one.
			return Decision{
				Reason:     "the key is over its volume quota",
				RetryAfter: time.Minute - now.Sub(b.windowStart),
			}
		}
		b.bytes += bytes
	}

	return allowed
}

// sweep drops buckets nothing has touched recently.
//
// It runs when a new key appears rather than on a timer: a limiter with no
// traffic should not hold a goroutine, and the only way the map grows is a key
// arriving.
func (l *Limiter) sweep(now time.Time) {
	if len(l.buckets) < 64 {
		return
	}
	for prefix, b := range l.buckets {
		if now.Sub(b.seen) > idleBucketTTL {
			delete(l.buckets, prefix)
		}
	}
}
