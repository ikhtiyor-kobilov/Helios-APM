package main

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"
)

func TestWithRetries(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	waits := []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}

	calls := 0
	err := withRetries(context.Background(), logger, "migrate", waits, func() error {
		calls++
		if calls < 3 {
			return errors.New("connection reset")
		}
		return nil
	})
	if err != nil || calls != 3 {
		t.Fatalf("err = %v after %d calls, want success on the third", err, calls)
	}

	calls = 0
	err = withRetries(context.Background(), logger, "migrate", waits, func() error { calls++; return errors.New("still down") })
	if err == nil || calls != len(waits)+1 {
		t.Fatalf("err = %v after %d calls, want the last error after %d", err, calls, len(waits)+1)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	calls = 0
	_ = withRetries(ctx, logger, "migrate", waits, func() error { calls++; return errors.New("down") })
	if calls != 1 {
		t.Fatalf("a cancelled context retried %d times", calls-1)
	}
}
