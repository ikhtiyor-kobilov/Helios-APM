//go:build integration

package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
	pgstore "github.com/helios-io/helios/internal/storage/postgres"
)

func TestDiagnosticSessions_StartExtendStop(t *testing.T) {
	store := pgstore.NewDiagnosticSessionStore(connectClient(t))
	ctx := context.Background()
	service := fmt.Sprintf("diag-%d", time.Now().UnixNano())

	first, err := store.StartDiagnosticSession(ctx, model.DiagnosticSession{
		Service: service, Transaction: "POST /checkout", Minutes: 5,
	})
	if err != nil {
		t.Fatalf("StartDiagnosticSession: %v", err)
	}
	if got := first.EndsAt.Sub(first.StartsAt); got < 4*time.Minute || got > 6*time.Minute {
		t.Errorf("a 5-minute session runs %v", got)
	}

	// The same transaction again extends the running session.
	again, err := store.StartDiagnosticSession(ctx, model.DiagnosticSession{
		Service: service, Transaction: "POST /checkout", Minutes: 30,
	})
	if err != nil {
		t.Fatalf("second StartDiagnosticSession: %v", err)
	}
	if again.ID != first.ID || !again.EndsAt.After(first.EndsAt) {
		t.Errorf("a second start made %+v, want the first extended", again)
	}

	active, err := store.ActiveDiagnosticSessions(ctx)
	if err != nil {
		t.Fatalf("ActiveDiagnosticSessions: %v", err)
	}
	found := 0
	for _, s := range active {
		if s.Service == service {
			found++
		}
	}
	if found != 1 {
		t.Errorf("%d active sessions for the service, want 1", found)
	}

	if err := store.StopDiagnosticSession(ctx, first.ID); err != nil {
		t.Fatalf("StopDiagnosticSession: %v", err)
	}
	if err := store.StopDiagnosticSession(ctx, first.ID); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("stopping twice: err = %v, want ErrNotFound", err)
	}
	recent, err := store.DiagnosticSessions(ctx, time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatalf("DiagnosticSessions: %v", err)
	}
	for _, s := range recent {
		if s.ID == first.ID && s.EndsAt.After(time.Now()) {
			t.Errorf("a stopped session still runs: %+v", s)
		}
	}
	if len(recent) == 0 {
		t.Error("a session that ended a moment ago is not in the recent list")
	}
}
