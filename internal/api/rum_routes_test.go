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

type fakeRUM struct{ filter model.RUMFilter }

func (f *fakeRUM) RUMApps(_ context.Context, filter model.RUMFilter) ([]model.RUMApp, error) {
	f.filter = filter
	return []model.RUMApp{{Service: "shop-web", Views: 10}}, nil
}

func (f *fakeRUM) RUMOverview(_ context.Context, filter model.RUMFilter) (model.RUMOverview, error) {
	f.filter = filter
	v := model.Vitals{LCP: 4100}
	v.Rate()
	return model.RUMOverview{Service: filter.Service, Views: 10, Vitals: v}, nil
}

func TestRUM_AppsAndOverview(t *testing.T) {
	rum := &fakeRUM{}
	srv, err := api.NewServer(api.Options{
		Store: &fakeStore{}, Logger: slog.New(slog.DiscardHandler), Version: "test",
		Now: func() time.Time { return now }, RUM: rum,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	rec := get(t, srv, "/api/v1/rum?range=24h")
	assertStatus(t, rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), `"service":"shop-web"`) {
		t.Errorf("apps body = %s", rec.Body)
	}

	rec = get(t, srv, "/api/v1/rum/shop-web?range=24h&env=production")
	assertStatus(t, rec, http.StatusOK)
	if rum.filter.Service != "shop-web" || rum.filter.Environment != "production" {
		t.Errorf("filter = %+v", rum.filter)
	}
	if !strings.Contains(rec.Body.String(), `"lcp":"poor"`) {
		t.Errorf("overview body = %s, want the LCP graded poor", rec.Body)
	}
}

func TestRUM_AbsentWithoutAStore(t *testing.T) {
	assertStatus(t, get(t, newServer(t, &fakeStore{}), "/api/v1/rum"), http.StatusNotFound)
}
