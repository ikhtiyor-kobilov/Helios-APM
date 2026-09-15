package provision

import (
	"context"
	"fmt"
	"log/slog"
	"time"
)

// Store is where a plan is written down. Both halves are idempotent: writing a
// plan twice leaves one copy, and marking a service twice is the same row.
type Store interface {
	// WriteDefaults inserts what is not already there and leaves what is.
	WriteDefaults(ctx context.Context, plan Plan) error
	// MarkProvisioned records that this service has had its turn, which is
	// what keeps a deleted default deleted.
	MarkProvisioned(ctx context.Context, service, environment string, at time.Time) error
}

// Provisioner turns a sighting into the plan above.
type Provisioner struct {
	store  Store
	logger *slog.Logger
}

// New returns a provisioner. A nil store is allowed and makes every call a
// no-op: a collector running without a control plane has discovered a service
// it has nowhere to write about.
func New(store Store, logger *slog.Logger) *Provisioner {
	if logger == nil {
		logger = slog.Default()
	}
	return &Provisioner{store: store, logger: logger}
}

// ProvisionDefaults writes one service's default protection.
//
// The order is deliberate: the defaults are written first and the service is
// marked afterwards. A failure between the two costs one retry on the next
// sighting — ten seconds later — because every insert behind WriteDefaults is
// idempotent. The other order would mark a service whose rules never landed,
// and it would stay unprotected for as long as the instance lives.
func (p *Provisioner) ProvisionDefaults(ctx context.Context, service, environment string, at time.Time) error {
	if p == nil || p.store == nil {
		return nil
	}
	plan := Defaults(service, environment)
	if plan.Empty() {
		return nil
	}
	if err := p.store.WriteDefaults(ctx, plan); err != nil {
		return fmt.Errorf("write defaults for %s: %w", service, err)
	}
	if err := p.store.MarkProvisioned(ctx, service, environment, at); err != nil {
		return fmt.Errorf("mark %s provisioned: %w", service, err)
	}
	p.logger.Info("a newly discovered service was given its default protection",
		"service", service, "environment", environment,
		"objectives", len(plan.SLOs), "rules", len(plan.Rules))
	return nil
}
