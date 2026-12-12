package auth

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// AuditEntry is one recorded action.
//
// The tags are here rather than on a separate response type because this
// struct is what the audit endpoint returns: the rest of the API is snake_case,
// and a single endpoint answering in Go field names would be a shape every
// client had to special-case.
type AuditEntry struct {
	ActorUserID   int64 `json:"actor_user_id,omitempty"`
	ActorAPIKeyID int64 `json:"actor_api_key_id,omitempty"`
	// ActorLabel is stored as text as well, so a deleted user's actions still
	// say who took them.
	ActorLabel string `json:"actor"`

	Action     string `json:"action"`
	TargetKind string `json:"target_kind,omitempty"`
	TargetID   string `json:"target_id,omitempty"`
	StatusCode int    `json:"status_code"`

	IP        string         `json:"ip,omitempty"`
	UserAgent string         `json:"user_agent,omitempty"`
	Metadata  map[string]any `json:"metadata,omitempty"`

	OccurredAt time.Time `json:"occurred_at"`
}

// AuditFilter selects rows for the audit endpoint.
type AuditFilter struct {
	ActorUserID int64
	From        time.Time
	To          time.Time
	Limit       int
	// Action matches part of the action, case ignored: "settings" finds every
	// change to the instance settings, "DELETE" every deletion.
	Action string
	// Failed keeps only the requests that were refused (status 400 and up).
	Failed bool
}

// AuditSink is where the middleware sends rows. It has no error return: a
// handler cannot do anything useful about a failed audit write, and making it
// try would put the audit log on the request's critical path.
type AuditSink interface {
	Append(ctx context.Context, e AuditEntry)
}

// auditStore is the half of Store that BufferedAudit needs.
type auditStore interface {
	AppendAudit(ctx context.Context, e AuditEntry) error
}

// BufferedAudit writes audit rows off the request path.
//
// The buffer is a latency optimisation, not a durability one: when it is full
// the write happens synchronously instead. Losing latency is acceptable and
// losing evidence is not, so there is no path here that drops a row.
type BufferedAudit struct {
	store  auditStore
	logger *slog.Logger
	queue  chan AuditEntry

	// syncMu serialises the fallback path against itself. Without it a burst
	// past the buffer would hit the store from every request goroutine at once,
	// which is the moment the database is least able to take it.
	syncMu sync.Mutex

	wg       sync.WaitGroup
	closeOne sync.Once
}

func NewBufferedAudit(store auditStore, logger *slog.Logger, size int) *BufferedAudit {
	if logger == nil {
		logger = slog.Default()
	}
	if size < 1 {
		size = 1
	}
	b := &BufferedAudit{
		store:  store,
		logger: logger,
		queue:  make(chan AuditEntry, size),
	}
	b.wg.Add(1)
	go b.drain()
	return b
}

func (b *BufferedAudit) drain() {
	defer b.wg.Done()
	for entry := range b.queue {
		b.write(context.Background(), entry)
	}
}

func (b *BufferedAudit) write(ctx context.Context, e AuditEntry) {
	if err := b.store.AppendAudit(ctx, e); err != nil {
		// The row is lost at this point; saying so loudly is all that is left,
		// and an operator watching the log can see the gap.
		b.logger.Error("audit row could not be stored",
			"action", e.Action, "actor", e.ActorLabel, "error", err)
	}
}

// Append records an action, off the request path when it can be.
func (b *BufferedAudit) Append(ctx context.Context, e AuditEntry) {
	if e.OccurredAt.IsZero() {
		e.OccurredAt = time.Now().UTC()
	}
	select {
	case b.queue <- e:
	default:
		b.syncMu.Lock()
		defer b.syncMu.Unlock()
		b.write(ctx, e)
	}
}

// Close drains what is queued and stops the writer. It is safe to call twice,
// because shutdown paths tend to run more than once.
func (b *BufferedAudit) Close(context.Context) error {
	b.closeOne.Do(func() {
		close(b.queue)
		b.wg.Wait()
	})
	return nil
}

// NopAudit discards entries. It is what the API uses when the control plane is
// unavailable and authentication is off, so the middleware never has to check
// for a nil sink.
type NopAudit struct{}

func (NopAudit) Append(context.Context, AuditEntry) {}
