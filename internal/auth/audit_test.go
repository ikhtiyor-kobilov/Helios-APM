package auth_test

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/auth"
)

func TestBufferedAudit_WritesThrough(t *testing.T) {
	store := newFakeStore()
	sink := auth.NewBufferedAudit(store, slog.New(slog.NewTextHandler(io.Discard, nil)), 16)

	sink.Append(context.Background(), auth.AuditEntry{Action: "POST /api/v1/admin/users", ActorLabel: "sre@example.com"})
	if err := sink.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if store.auditLen() != 1 || store.audit[0].Action != "POST /api/v1/admin/users" {
		t.Fatalf("audit = %+v", store.audit)
	}
}

// TestBufferedAudit_FullBufferFallsBackToSynchronous pins the rule that an
// audit row must not be dropped: latency is worth losing, evidence is not.
func TestBufferedAudit_FullBufferFallsBackToSynchronous(t *testing.T) {
	store := newFakeStore()
	blocked := make(chan struct{})
	slow := &blockingStore{fakeStore: store, gate: blocked}

	sink := auth.NewBufferedAudit(slow, slog.New(slog.NewTextHandler(io.Discard, nil)), 1)
	// The gate opens on its own: the fallback path blocks the caller, so a
	// test that closed it after the loop would deadlock on its own assertion.
	go func() {
		time.Sleep(50 * time.Millisecond)
		close(blocked)
	}()
	for i := 0; i < 8; i++ {
		sink.Append(context.Background(), auth.AuditEntry{Action: "write", OccurredAt: time.Now()})
	}
	if err := sink.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if got := slow.fakeStore.auditLen(); got != 8 {
		t.Fatalf("stored %d entries, want all 8: a full buffer must block, not drop", got)
	}
}

// blockingStore holds the first writes until its gate opens, which is how the
// test fills the buffer deterministically.
type blockingStore struct {
	*fakeStore
	gate chan struct{}
}

func (b *blockingStore) AppendAudit(ctx context.Context, e auth.AuditEntry) error {
	<-b.gate
	return b.fakeStore.AppendAudit(ctx, e)
}
