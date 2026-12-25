package ingest

import (
	"testing"
	"time"

	"github.com/sirius-io/sirius/internal/auth"
)

func TestLimiter_LetsAnUnlimitedKeyThrough(t *testing.T) {
	l := NewLimiter()
	// Every key issued before phase 18 has this quota, and an upgrade that
	// started refusing them would be an outage nobody configured.
	for i := 0; i < 1000; i++ {
		if !l.Allow("srsk_abc", auth.Quota{}, 1<<20).Allowed {
			t.Fatalf("an unlimited key was refused on request %d", i)
		}
	}
}

func TestLimiter_RefusesARequestLoop(t *testing.T) {
	l := NewLimiter()
	at := time.Unix(1_800_000_000, 0)
	l.now = func() time.Time { return at }

	quota := auth.Quota{RPS: 5}
	for i := 0; i < 5; i++ {
		if !l.Allow("srsk_abc", quota, 100).Allowed {
			t.Fatalf("request %d was refused inside the allowance", i)
		}
	}

	decision := l.Allow("srsk_abc", quota, 100)
	if decision.Allowed {
		t.Fatal("the sixth request in one second was allowed")
	}
	if decision.RetryAfter < time.Second {
		// Anything shorter rounds to zero in the Retry-After header, which
		// reads as "retry now" and produces the loop being refused.
		t.Errorf("retry after %s, want at least a second", decision.RetryAfter)
	}

	// A second later the allowance is back, and only the allowance — not a
	// burst made of every second the key was quiet.
	at = at.Add(10 * time.Second)
	allowedNow := 0
	for i := 0; i < 20; i++ {
		if l.Allow("srsk_abc", quota, 100).Allowed {
			allowedNow++
		}
	}
	if allowedNow != 5 {
		t.Errorf("%d requests allowed after a ten second pause, want one second's worth", allowedNow)
	}
}

func TestLimiter_RefusesOneEnormousPayload(t *testing.T) {
	l := NewLimiter()
	at := time.Unix(1_800_000_000, 0)
	l.now = func() time.Time { return at }

	// A request count would wave this through: it is one request.
	quota := auth.Quota{BytesPerMinute: 1 << 20}
	if !l.Allow("srsk_abc", quota, 1<<19).Allowed {
		t.Fatal("half the minute's volume was refused")
	}
	if l.Allow("srsk_abc", quota, 1<<20).Allowed {
		t.Fatal("a payload past the minute's volume was allowed")
	}

	at = at.Add(time.Minute)
	if !l.Allow("srsk_abc", quota, 1<<19).Allowed {
		t.Error("the volume window did not reset after a minute")
	}
}

func TestLimiter_CountsEachKeySeparately(t *testing.T) {
	l := NewLimiter()
	at := time.Unix(1_800_000_000, 0)
	l.now = func() time.Time { return at }

	quota := auth.Quota{RPS: 1}
	if !l.Allow("srsk_noisy", quota, 1).Allowed {
		t.Fatal("the first key was refused its own allowance")
	}
	if l.Allow("srsk_noisy", quota, 1).Allowed {
		t.Fatal("the noisy key was not throttled")
	}
	// The whole point: one exporter in a loop must not cost every other
	// service its spans.
	if !l.Allow("srsk_quiet", quota, 1).Allowed {
		t.Error("a second key was refused because another one was noisy")
	}
}

func TestLimiter_ForgetsIdleKeys(t *testing.T) {
	l := NewLimiter()
	at := time.Unix(1_800_000_000, 0)
	l.now = func() time.Time { return at }
	quota := auth.Quota{RPS: 1}

	for i := 0; i < 80; i++ {
		l.Allow(prefix(i), quota, 1)
	}
	at = at.Add(10 * time.Minute)
	// The sweep runs when a new key appears, so one more arrival is what
	// collects the eighty that went quiet.
	l.Allow("srsk_new", quota, 1)

	l.mu.Lock()
	held := len(l.buckets)
	l.mu.Unlock()
	if held != 1 {
		t.Errorf("%d buckets held after ten idle minutes, want only the live one", held)
	}
}

func prefix(i int) string {
	return "srsk_" + string(rune('a'+i%26)) + string(rune('a'+i/26))
}
