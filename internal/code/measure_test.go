package code

import (
	"context"
	"testing"
	"time"
)

// fakeRuntime stands in for the telemetry store. It records what it was asked,
// because the window and the scope are the two things Analyze must not invent.
type fakeRuntime struct {
	stats  []LocationStats
	proof  ProofInput
	asked  []RuntimeQuery
	proofs []ProofQuery
}

func (f *fakeRuntime) CodeLocations(_ context.Context, q RuntimeQuery) ([]LocationStats, error) {
	f.asked = append(f.asked, q)
	return f.stats, nil
}

func (f *fakeRuntime) CodeProof(_ context.Context, q ProofQuery) (ProofInput, error) {
	f.proofs = append(f.proofs, q)
	return f.proof, nil
}

func analyzableService(t *testing.T, runtime *fakeRuntime) (*Service, *memoryStore) {
	t.Helper()
	service, store, _ := newTestService(t)
	service.WithRuntime(runtime)
	if _, err := service.Index(context.Background(), 1, true); err != nil {
		t.Fatalf("Index: %v", err)
	}
	return service, store
}

// The whole point of the phase: a location the runtime is paying for, at a line
// a rule already flagged, must come back as one diagnosis carrying both.
func TestAnalyzeFusesMeasuredLocationsWithStaticFindings(t *testing.T) {
	runtime := &fakeRuntime{stats: []LocationStats{
		{File: "internal/pay/client.go", Line: 4, Function: "Charge", Errors: 900, Executions: 1000, LatencyNS: 9e9},
		{File: "internal/api/routes.go", Line: 7, Function: "getOrder", Errors: 0, Executions: 5000, LatencyNS: 1e9},
	}}
	service, store := analyzableService(t, runtime)

	to := time.Now()
	from := to.Add(-time.Hour)
	analysis, err := service.Analyze(context.Background(), AnalyzeRequest{
		Service: "orders-api", From: from, To: to,
	})
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}

	if len(runtime.asked) != 1 || !runtime.asked[0].From.Equal(from) || runtime.asked[0].Service != "orders-api" {
		t.Fatalf("the runtime was asked %+v", runtime.asked)
	}
	if len(analysis.Hotspots) != 2 || analysis.Hotspots[0].File != "internal/pay/client.go" {
		t.Fatalf("hotspots = %+v", analysis.Hotspots)
	}
	// Scoring a window stores it: the hotspot endpoint reads what this wrote.
	if len(store.hotspots) != 2 {
		t.Fatalf("the window was not stored: %+v", store.hotspots)
	}

	top := analysis.Diagnoses[0]
	if top.File != "internal/pay/client.go" {
		t.Fatalf("top diagnosis = %+v", top)
	}
	if top.Runtime == nil || len(top.Static) == 0 {
		t.Fatalf("the diagnosis carries only one side: runtime=%v static=%+v", top.Runtime != nil, top.Static)
	}
}

// A window with no code attributes in it is a normal state — most services are
// not instrumented with them — and must not read as an empty repository.
func TestAnalyzeWithNoMeasuredLocationsIsEmptyNotAnError(t *testing.T) {
	service, _ := analyzableService(t, &fakeRuntime{})
	analysis, err := service.Analyze(context.Background(), AnalyzeRequest{
		Service: "orders-api", From: time.Now().Add(-time.Hour), To: time.Now(),
	})
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if len(analysis.Hotspots) != 0 || len(analysis.Diagnoses) != 0 {
		t.Fatalf("analysis = %+v", analysis)
	}
}

// Without a telemetry store there is nothing to measure, and answering with an
// empty analysis would read as "your code is fine".
func TestAnalyzeWithoutARuntimeSaysSo(t *testing.T) {
	service, _, _ := newTestService(t)
	if _, err := service.Analyze(context.Background(), AnalyzeRequest{Service: "orders-api"}); err == nil {
		t.Fatal("a service with no runtime analysed anyway")
	}
}

// Prove is only worth anything if the numbers are measured. The service's job
// is to fetch them and to name the function the caller only knew as a line.
func TestProveLocationMeasuresAndNamesTheFunction(t *testing.T) {
	runtime := &fakeRuntime{proof: ProofInput{
		Executions: 81292, Failures: 18392, Timeouts: 18392,
		DependencyP99MS: 4100, FailedTraceShare: 0.92,
	}}
	service, _ := analyzableService(t, runtime)

	proof, err := service.ProveLocation(context.Background(), ProveRequest{
		Service: "orders-api", File: "internal/pay/client.go", Line: 4, LocalTimeoutMS: 3000,
		From: time.Now().Add(-time.Hour), To: time.Now(),
	})
	if err != nil {
		t.Fatalf("ProveLocation: %v", err)
	}
	if !proof.Proven {
		t.Fatalf("proof = %+v", proof)
	}
	if proof.Function == "" {
		t.Fatal("the symbol index knows the function at that line and the proof does not name it")
	}
	if len(runtime.proofs) != 1 || runtime.proofs[0].File != "internal/pay/client.go" {
		t.Fatalf("the runtime was asked %+v", runtime.proofs)
	}
	if proof.FailureRate < 22 || proof.FailureRate > 23 {
		t.Fatalf("failure rate = %.1f", proof.FailureRate)
	}
}
