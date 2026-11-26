package api_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/helios-io/helios/internal/model"
)

type coveredLogs struct {
	fakeLogs
	asked    []string
	window   model.TimeRange
	coverage map[string]model.FailureLogs
}

func (c *coveredLogs) LogCoverage(_ context.Context, services []string, window model.TimeRange) (map[string]model.FailureLogs, error) {
	c.asked, c.window = services, window
	return c.coverage, nil
}

// A trace with no log lines is answered per service, each with the one of
// three reasons that has its own fix.
func TestLogCoverage_SaysPerServiceWhyThereIsNoLine(t *testing.T) {
	logs := &coveredLogs{coverage: map[string]model.FailureLogs{
		"runbook-api": model.FailureLogsUntraced, "runbook-web": model.FailureLogsNoError,
	}}
	srv := newSignalServer(t, logs, nil)

	rec := get(t, srv, "/api/v1/logs/coverage?range=1h&service=runbook-api&service=runbook-web")
	assertStatus(t, rec, http.StatusOK)
	got := decode[struct {
		Coverage map[string]model.FailureLogs `json:"coverage"`
	}](t, rec)
	if got.Coverage["runbook-api"] != model.FailureLogsUntraced || got.Coverage["runbook-web"] != model.FailureLogsNoError {
		t.Fatalf("coverage = %+v", got.Coverage)
	}
	if len(logs.asked) != 2 || logs.window.Duration() <= 0 {
		t.Errorf("asked %v over %s", logs.asked, logs.window.Duration())
	}

	assertStatus(t, get(t, srv, "/api/v1/logs/coverage?range=1h"), http.StatusBadRequest)

	// A store that cannot say leaves the answer empty rather than guessing.
	rec = get(t, newSignalServer(t, &fakeLogs{}, nil), "/api/v1/logs/coverage?range=1h&service=a")
	assertStatus(t, rec, http.StatusOK)
	if got := decode[struct {
		Coverage map[string]model.FailureLogs `json:"coverage"`
	}](t, rec); len(got.Coverage) != 0 {
		t.Errorf("coverage = %+v, want none from a store without it", got.Coverage)
	}
}
