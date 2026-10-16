package model_test

import (
	"errors"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// The Go copy of clickhouse.transactionNameExpr: the sampler names a trace the
// way the transaction list does, or a session started from the list would
// match nothing it shows.
func TestTransactionName(t *testing.T) {
	for raw, want := range map[string]string{
		"GET /orders/8412": "GET /orders/{id}",
		"GET /v2/orders":   "GET /v2/orders",
		"GET /users/3f2504e0-4f89-11d3-9a0c-0305e82c3301/x": "GET /users/{uuid}/x",
		"GET /blobs/0123456789abcdef0123":                   "GET /blobs/{hash}",
		"GET /people/ana@example.com":                       "GET /people/{email}",
		"POST /checkout":                                    "POST /checkout",
		"GET /orders/2/items/7":                             "GET /orders/{id}/items/{id}",
		"SELECT orders":                                     "SELECT orders",
		"GET /a//b":                                         "GET /a//b",
		"GET /deadbeef":                                     "GET /deadbeef",
	} {
		if got := model.TransactionName(raw); got != want {
			t.Errorf("TransactionName(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestDiagnosticSession_Validate(t *testing.T) {
	ok := model.DiagnosticSession{Service: "checkout", Transaction: "POST /checkout", Minutes: 15}
	if err := ok.Validate(); err != nil {
		t.Fatalf("refused: %v", err)
	}
	for name, s := range map[string]model.DiagnosticSession{
		"no service":     {Transaction: "POST /checkout", Minutes: 15},
		"no transaction": {Service: "checkout", Minutes: 15},
		"no minutes":     {Service: "checkout", Transaction: "POST /checkout"},
		"too long":       {Service: "checkout", Transaction: "POST /checkout", Minutes: model.MaxDiagnosticMinutes + 1},
	} {
		if err := s.Validate(); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("%s: accepted, err = %v", name, err)
		}
	}
}

func TestDiagnosticSession_ActiveAt(t *testing.T) {
	start := time.Date(2026, 10, 16, 12, 0, 0, 0, time.UTC)
	s := model.DiagnosticSession{StartsAt: start, EndsAt: start.Add(15 * time.Minute)}
	if !s.ActiveAt(start) || !s.ActiveAt(start.Add(14*time.Minute)) {
		t.Error("not active inside its window")
	}
	if s.ActiveAt(start.Add(15*time.Minute)) || s.ActiveAt(start.Add(-time.Second)) {
		t.Error("active outside its window")
	}
}
