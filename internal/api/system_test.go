package api_test

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/api"
	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/telemetry"
)

type systemBody struct {
	Version string `json:"version"`
	Ready   []struct {
		Name string `json:"name"`
		OK   bool   `json:"ok"`
	} `json:"ready"`
	Workers      []telemetry.WorkerStatus `json:"workers"`
	Storage      *model.StorageStats      `json:"storage"`
	StorageError string                   `json:"storage_error"`
	ControlPlane *model.ControlPlaneStats `json:"control_plane"`
	API          struct {
		Routes []struct {
			Route  string  `json:"route"`
			Count  uint64  `json:"count"`
			Errors uint64  `json:"errors"`
			MeanMS float64 `json:"mean_ms"`
		} `json:"routes"`
		Streams int64 `json:"active_streams"`
	} `json:"api"`
}

func TestSystem_ReportsEveryPartAndSurvivesOneFailing(t *testing.T) {
	workers := telemetry.NewWorkers()
	observe := workers.Observer("alert-evaluator")
	observe(time.Now().Add(-time.Second), true, errors.New("clickhouse timeout"))

	srv, err := api.NewServer(api.Options{
		Store:   &fakeStore{},
		Logger:  slog.New(slog.DiscardHandler),
		Version: "test",
		Now:     func() time.Time { return now },
		Workers: workers,
		StorageStats: func(context.Context) (model.StorageStats, error) {
			return model.StorageStats{}, errors.New("dial tcp 10.0.0.7:9000")
		},
		ControlPlaneStats: func(context.Context) (model.ControlPlaneStats, error) {
			return model.ControlPlaneStats{PoolMax: 10, PoolAcquired: 9}, nil
		},
		Readiness: []api.ReadinessCheck{{Name: "postgres", Check: func(context.Context) error { return nil }}},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Traffic the route counters can see.
	get(t, srv, "/api/v1/services")
	get(t, srv, "/api/v1/services")

	rec := get(t, srv, "/api/v1/system")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	body := decode[systemBody](t, rec)
	if body.Version != "test" || len(body.Ready) != 1 || !body.Ready[0].OK {
		t.Fatalf("version/ready = %+v", body)
	}
	if len(body.Workers) != 1 || body.Workers[0].Failures != 1 {
		t.Fatalf("workers = %+v", body.Workers)
	}
	// ClickHouse failing costs its section, with a sentence that names no host.
	if body.Storage != nil || body.StorageError == "" || containsHost(body.StorageError) {
		t.Fatalf("storage = %+v, error = %q", body.Storage, body.StorageError)
	}
	if body.ControlPlane == nil || body.ControlPlane.PoolAcquired != 9 {
		t.Fatalf("control plane = %+v", body.ControlPlane)
	}
	var services uint64
	for _, route := range body.API.Routes {
		if route.Route == "GET /api/v1/services" {
			services = route.Count
		}
	}
	if services != 2 {
		t.Fatalf("routes = %+v, want two calls to the services list", body.API.Routes)
	}
}

func containsHost(s string) bool {
	for _, needle := range []string{"10.0.0.7", "9000", "dial"} {
		if strings.Contains(s, needle) {
			return true
		}
	}
	return false
}

// The page is an operator's: it names worker errors and storage layout.
func TestSystem_IsNotForAViewer(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)
	rec := request(t, h.handler, http.MethodGet, "/api/v1/system", "", withSession(token, csrf))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 for a viewer", rec.Code)
	}
}
