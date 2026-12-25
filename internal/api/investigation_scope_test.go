package api

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sirius-io/sirius/internal/investigate"
	"github.com/sirius-io/sirius/internal/model"
)

func TestSnapshotWithin(t *testing.T) {
	raw, err := json.Marshal(model.RCAResult{
		Algorithm: "x", Narrative: "ledger moved first",
		Causes: []model.RCACause{{Kind: model.CauseService, Service: "ledger"}, {Kind: model.CauseService, Service: "checkout"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	got := string(snapshotWithin(raw, []string{"checkout"}))
	if strings.Contains(got, "ledger") || !strings.Contains(got, "checkout") {
		t.Errorf("snapshot = %s", got)
	}
	if string(snapshotWithin(raw, nil)) != string(raw) {
		t.Error("an unscoped caller is served the snapshot as it was taken")
	}
	if got := snapshotWithin([]byte("not json"), []string{"checkout"}); got != nil {
		t.Errorf("an unreadable snapshot was served: %s", got)
	}
}

func TestScopedInvestigations_ComputesOncePerScope(t *testing.T) {
	var cache scopedInvestigations
	var runs atomic.Int32
	compute := func(context.Context) (investigate.Investigation, error) {
		runs.Add(1)
		time.Sleep(20 * time.Millisecond)
		return investigate.Investigation{IncidentID: 1}, nil
	}

	at := time.Now()
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() {
			if _, err := cache.get(t.Context(), scopedKey(1, at, []string{"b", "a"}), compute); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if _, err := cache.get(t.Context(), scopedKey(1, at, []string{"a", "b"}), compute); err != nil {
		t.Fatal(err)
	}
	if runs.Load() != 1 {
		t.Errorf("computed %d times for one scope, want 1", runs.Load())
	}
	if scopedKey(1, at, []string{"a"}) == scopedKey(1, at, []string{"a", "b"}) {
		t.Error("two scopes share an answer")
	}

	failed := errors.New("clickhouse is down")
	if _, err := cache.get(t.Context(), "x", func(context.Context) (investigate.Investigation, error) {
		return investigate.Investigation{}, failed
	}); !errors.Is(err, failed) {
		t.Fatalf("err = %v", err)
	}
	if _, err := cache.get(t.Context(), "x", compute); err != nil {
		t.Errorf("a failure was remembered: %v", err)
	}
	for i := range scopedInvestigationsKept * 2 {
		_, _ = cache.get(t.Context(), scopedKey(int64(i), at, nil), func(context.Context) (investigate.Investigation, error) {
			return investigate.Investigation{}, nil
		})
	}
	if len(cache.entries) > scopedInvestigationsKept || len(cache.order) != len(cache.entries) {
		t.Errorf("%d entries, %d in order: the cache is not bounded", len(cache.entries), len(cache.order))
	}
}

func TestLoggedPath_LeavesOutTheInvitationToken(t *testing.T) {
	for path, want := range map[string]string{
		"/api/v1/invitations/abc123":        "/api/v1/invitations/[token]",
		"/api/v1/invitations/abc123/accept": "/api/v1/invitations/[token]/accept",
		"/api/v1/services/orders":           "/api/v1/services/orders",
	} {
		if got := loggedPath(path); got != want {
			t.Errorf("loggedPath(%q) = %q, want %q", path, got, want)
		}
	}
}
