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

type fakeInfrastructure struct {
	filter model.InfrastructureFilter
}

func (f *fakeInfrastructure) Infrastructure(_ context.Context, filter model.InfrastructureFilter) (model.Infrastructure, error) {
	f.filter = filter
	return model.Infrastructure{
		Hosts:      []model.Host{{Name: "swarm-1", CPU: 0.91, Saturated: true}},
		Containers: []model.Container{},
	}, nil
}

func TestInfrastructure_PassesTheWindowAndStep(t *testing.T) {
	infra := &fakeInfrastructure{}
	srv, err := api.NewServer(api.Options{
		Store: &fakeStore{}, Infrastructure: infra,
		Logger: slog.New(slog.DiscardHandler), Version: "test",
		Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	rec := get(t, srv, "/api/v1/infrastructure?range=1h&env=production&step=5m")
	assertStatus(t, rec, http.StatusOK)
	if infra.filter.Environment != "production" || infra.filter.Step != 5*time.Minute {
		t.Errorf("filter = %+v", infra.filter)
	}
	if !strings.Contains(rec.Body.String(), `"swarm-1"`) {
		t.Errorf("body = %s", rec.Body.String())
	}
}

// Without the metric pillar there is nothing to read hosts from, and the
// route is a 404 rather than an empty page that looks like an idle estate.
func TestInfrastructure_IsNotRegisteredWithoutMetrics(t *testing.T) {
	assertStatus(t, get(t, newServer(t, &fakeStore{}), "/api/v1/infrastructure"), http.StatusNotFound)
}
