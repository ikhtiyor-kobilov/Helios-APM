package api_test

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/api"
	"github.com/helios-io/helios/internal/model"
)

type fakeBusiness struct{ filter model.BusinessFilter }

func (f *fakeBusiness) Business(_ context.Context, filter model.BusinessFilter) (model.BusinessReport, error) {
	f.filter = filter
	return model.BusinessReport{Service: filter.Service, Total: model.BusinessImpact{Users: 3, UsersFailed: 1, ValueFailed: 81}}, nil
}

func TestBusiness_UsesTheDefaultsUnlessConfigured(t *testing.T) {
	b := &fakeBusiness{}
	srv, err := api.NewServer(api.Options{
		Store: &fakeStore{}, Logger: slog.New(slog.DiscardHandler), Version: "test",
		Now: func() time.Time { return now }, Business: b,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	rec := get(t, srv, "/api/v1/services/checkout/business?range=1h")
	assertStatus(t, rec, http.StatusOK)
	if b.filter.Service != "checkout" || len(b.filter.UserAttributes) == 0 || b.filter.UserAttributes[0] != "enduser.id" {
		t.Fatalf("filter = %+v", b.filter)
	}
	if !strings.Contains(rec.Body.String(), `"users_failed":1`) {
		t.Errorf("body = %s", rec.Body)
	}

	srv, _ = api.NewServer(api.Options{
		Store: &fakeStore{}, Logger: slog.New(slog.DiscardHandler), Version: "test",
		Now: func() time.Time { return now }, Business: b,
		BusinessValueAttributes: []string{"cart.total"},
	})
	assertStatus(t, get(t, srv, "/api/v1/services/checkout/business?range=1h"), http.StatusOK)
	if len(b.filter.ValueAttributes) != 1 || b.filter.ValueAttributes[0] != "cart.total" {
		t.Fatalf("configured attributes were ignored: %+v", b.filter.ValueAttributes)
	}
}
