package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/pprof/profile"

	"github.com/helios-io/helios/internal/api"
	"github.com/helios-io/helios/internal/model"
)

type fakeProfiles struct {
	written []model.ProfileSample
	filter  model.ProfileFilter
	top     model.ProfileTop
}

func (f *fakeProfiles) WriteProfiles(_ context.Context, rows []model.ProfileSample) error {
	f.written = append(f.written, rows...)
	return nil
}

func (f *fakeProfiles) ProfileTop(_ context.Context, filter model.ProfileFilter) (model.ProfileTop, error) {
	f.filter = filter
	return f.top, nil
}

func profilesServer(t *testing.T, p api.Profiles) http.Handler {
	t.Helper()
	srv, err := api.NewServer(api.Options{
		Store: &fakeStore{}, Profiles: p,
		Logger: slog.New(slog.DiscardHandler), Version: "test",
		Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	return srv
}

func pprofBody(t *testing.T) []byte {
	t.Helper()
	fn := &profile.Function{ID: 1, Name: "main.handle", Filename: "/app/server.go"}
	loc := &profile.Location{ID: 1, Line: []profile.Line{{Function: fn, Line: 40}}}
	p := &profile.Profile{
		SampleType: []*profile.ValueType{{Type: "cpu", Unit: "nanoseconds"}},
		Function:   []*profile.Function{fn},
		Location:   []*profile.Location{loc},
		Sample:     []*profile.Sample{{Location: []*profile.Location{loc}, Value: []int64{250_000_000}}},
	}
	var buf bytes.Buffer
	if err := p.Write(&buf); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// The documentation has told users to POST pprof here since the profiles
// table was made; the route did not exist.
func TestProfiles_IngestStoresAPprofFile(t *testing.T) {
	store := &fakeProfiles{}
	h := profilesServer(t, store)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/ingest/profiles?service=checkout&env=production&type=cpu&version=v2", bytes.NewReader(pprofBody(t)))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	assertStatus(t, rec, http.StatusAccepted)

	if len(store.written) != 1 || store.written[0].Service != "checkout" || store.written[0].Value != 250_000_000 ||
		store.written[0].Stack[0] != "main.handle\t/app/server.go:40" {
		t.Fatalf("written = %+v", store.written)
	}
}

func TestProfiles_IngestSaysWhatIsMissing(t *testing.T) {
	h := profilesServer(t, &fakeProfiles{})
	for _, target := range []string{
		"/api/v1/ingest/profiles?type=cpu",
		"/api/v1/ingest/profiles?service=checkout&type=flame",
		"/api/v1/ingest/profiles?service=checkout&type=cpu",
	} {
		req := httptest.NewRequest(http.MethodPost, target, bytes.NewReader([]byte("not pprof")))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		assertStatus(t, rec, http.StatusBadRequest)
	}
}

func TestProfiles_ReadsOneServicesKind(t *testing.T) {
	store := &fakeProfiles{top: model.ProfileTop{
		ProfileType: "cpu", SampleType: "cpu", Unit: "nanoseconds", Total: 400,
		Functions: []model.ProfileFunction{{Function: "main.handle", Self: 300, Total: 400}},
	}}
	rec := get(t, profilesServer(t, store), "/api/v1/services/checkout/profiles?from=2026-08-30T11:00:00Z&to=2026-08-30T12:00:00Z&type=cpu&limit=20")
	assertStatus(t, rec, http.StatusOK)

	if store.filter.Service != "checkout" || store.filter.ProfileType != "cpu" || store.filter.Limit != 20 ||
		!store.filter.Range.From.Equal(time.Date(2026, 8, 30, 11, 0, 0, 0, time.UTC)) {
		t.Errorf("filter = %+v", store.filter)
	}
	var body model.ProfileTop
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Total != 400 || len(body.Functions) != 1 || body.Functions[0].Self != 300 {
		t.Errorf("body = %+v", body)
	}
}

func TestProfiles_RoutesAreAbsentWithoutAStore(t *testing.T) {
	rec := get(t, profilesServer(t, nil), "/api/v1/services/checkout/profiles")
	assertStatus(t, rec, http.StatusNotFound)
}
