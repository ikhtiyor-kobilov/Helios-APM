package provision_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/provision"
)

type fakeStore struct {
	written  []provision.Plan
	marked   []string
	writeErr error
	markErr  error
}

func (f *fakeStore) WriteDefaults(_ context.Context, plan provision.Plan) error {
	if f.writeErr != nil {
		return f.writeErr
	}
	f.written = append(f.written, plan)
	return nil
}

func (f *fakeStore) MarkProvisioned(_ context.Context, service, environment string, _ time.Time) error {
	if f.markErr != nil {
		return f.markErr
	}
	f.marked = append(f.marked, service+"/"+environment)
	return nil
}

func TestProvisionWritesThePlanAndMarksTheService(t *testing.T) {
	store := &fakeStore{}
	p := provision.New(store, nil)

	if err := p.ProvisionDefaults(context.Background(), "checkout", "production", time.Now()); err != nil {
		t.Fatalf("provision: %v", err)
	}
	if len(store.written) != 1 {
		t.Fatalf("want one plan written, got %d", len(store.written))
	}
	if len(store.written[0].Rules) != 3 || len(store.written[0].SLOs) != 1 {
		t.Errorf("the written plan is not the default one: %d slos, %d rules",
			len(store.written[0].SLOs), len(store.written[0].Rules))
	}
	if len(store.marked) != 1 || store.marked[0] != "checkout/production" {
		t.Errorf("marked = %v, want [checkout/production]", store.marked)
	}
}

// The mark is what stops a deleted default from being written again, so it must
// never be set for a service whose defaults did not reach the database. A
// failure here costs one retry on the next sighting, and every insert behind
// WriteDefaults is idempotent, so the retry is free.
func TestProvisionDoesNotMarkAServiceWhoseDefaultsFailed(t *testing.T) {
	store := &fakeStore{writeErr: errors.New("clickhouse is not the problem, postgres is")}
	p := provision.New(store, nil)

	err := p.ProvisionDefaults(context.Background(), "checkout", "production", time.Now())
	if err == nil {
		t.Fatal("a failed write was reported as success")
	}
	if len(store.marked) != 0 {
		t.Errorf("the service was marked provisioned after a failed write: %v", store.marked)
	}
}

func TestProvisionSkipsANamelessService(t *testing.T) {
	store := &fakeStore{}
	p := provision.New(store, nil)

	if err := p.ProvisionDefaults(context.Background(), "", "production", time.Now()); err != nil {
		t.Fatalf("provision: %v", err)
	}
	if len(store.written) != 0 || len(store.marked) != 0 {
		t.Error("a nameless service was provisioned")
	}
}

func TestProvisionWithoutAStoreDoesNothing(t *testing.T) {
	p := provision.New(nil, nil)
	if err := p.ProvisionDefaults(context.Background(), "checkout", "production", time.Now()); err != nil {
		t.Fatalf("a provisioner with no store should be a no-op, got %v", err)
	}
}
