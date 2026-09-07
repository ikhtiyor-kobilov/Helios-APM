package code

import (
	"context"
	"testing"
	"time"
)

func TestLocateRanksByMethod(t *testing.T) {
	git := testTree()
	index, err := NewIndexer(git).Index(context.Background(), validRepo(), "")
	if err != nil {
		t.Fatalf("Index: %v", err)
	}
	lookup := NewLookup(index)
	repo := validRepo()

	// Code attributes win, and the runtime's absolute container path resolves
	// to the repository-relative one.
	locations := Locate(lookup, repo, Signal{
		CodeFile: "/app/internal/pay/client.go", CodeLine: 4, CodeFunction: "Charge",
		HTTPMethod: "GET", HTTPRoute: "/api/orders/{id}", Commit: git.head,
	})
	if len(locations) == 0 {
		t.Fatal("nothing located")
	}
	top := locations[0]
	if top.Method != MethodCodeAttributes || top.Confidence != 1 {
		t.Fatalf("top location = %+v", top)
	}
	if top.File != "internal/pay/client.go" || top.Symbol != "Charge" {
		t.Fatalf("path not normalised: %+v", top)
	}
	if top.Links.File == "" || top.Links.Blame == "" {
		t.Fatalf("navigation links missing: %+v", top.Links)
	}

	// The endpoint route and the call path below it are still offered, at
	// lower confidence, because they are how a developer reads the code.
	sawEndpoint, sawCallPath := false, false
	for _, location := range locations {
		switch location.Method {
		case MethodEndpoint:
			sawEndpoint = true
		case MethodCallPath:
			sawCallPath = true
		}
		if location.Confidence > top.Confidence {
			t.Fatalf("locations are not ranked: %+v", locations)
		}
	}
	if !sawEndpoint || !sawCallPath {
		t.Fatalf("endpoint mapping missing from %+v", locations)
	}
}

func TestLocateFallsBackToTheEndpointWithoutCodeAttributes(t *testing.T) {
	git := testTree()
	index, _ := NewIndexer(git).Index(context.Background(), validRepo(), "")
	lookup := NewLookup(index)

	locations := Locate(lookup, validRepo(), Signal{HTTPMethod: "GET", HTTPRoute: "/api/orders/{id}"})
	if len(locations) == 0 {
		t.Fatal("nothing located from a route alone")
	}
	if locations[0].Method != MethodEndpoint {
		t.Fatalf("top method = %s", locations[0].Method)
	}
	if locations[0].Confidence >= 1 {
		t.Fatalf("a route match must not claim certainty: %+v", locations[0])
	}
}

func TestLocateFromAStackTrace(t *testing.T) {
	git := testTree()
	index, _ := NewIndexer(git).Index(context.Background(), validRepo(), "")
	lookup := NewLookup(index)

	const stack = `panic: timeout
goroutine 1 [running]:
/app/internal/pay/client.go:4 +0x1f
/usr/local/go/src/net/http/client.go:590 +0x2b`
	locations := Locate(lookup, validRepo(), Signal{Stack: stack})
	if len(locations) == 0 {
		t.Fatal("no frame resolved")
	}
	if locations[0].File != "internal/pay/client.go" || locations[0].Method != MethodStackFrame {
		t.Fatalf("frame = %+v", locations[0])
	}
	// A frame from the standard library is not in this repository, so it must
	// not be resolved to something that looks like it is.
	for _, location := range locations {
		if location.File == "net/http/client.go" {
			t.Fatalf("a foreign frame was mapped: %+v", location)
		}
	}
}

func TestParseStackAcrossRuntimes(t *testing.T) {
	cases := map[string]Frame{
		"\tat com.acme.pay.Client.charge(Client.java:184)": {Function: "com.acme.pay.Client.charge", File: "Client.java", Line: 184},
		`  File "/app/pay/client.py", line 184, in charge`: {Function: "charge", File: "/app/pay/client.py", Line: 184},
		"    at charge (/app/src/pay.js:184:12)":           {Function: "charge", File: "/app/src/pay.js", Line: 184},
	}
	for input, want := range cases {
		frames := ParseStack(input)
		if len(frames) != 1 {
			t.Fatalf("ParseStack(%q) = %+v", input, frames)
		}
		if frames[0] != want {
			t.Fatalf("ParseStack(%q) = %+v, want %+v", input, frames[0], want)
		}
	}
}

func TestHotspotScoring(t *testing.T) {
	now := time.Date(2026, 9, 6, 12, 0, 0, 0, time.UTC)
	stats := []LocationStats{
		{File: "pay/client.go", Line: 184, Function: "Charge", Errors: 900, Executions: 1000, LatencyNS: 9e9, LastChange: now.Add(-2 * time.Hour)},
		{File: "user/service.go", Line: 42, Function: "Load", Errors: 0, Executions: 9000, LatencyNS: 1e9, LastChange: now.AddDate(0, -8, 0)},
	}
	hotspots := Hotspots(stats, HotspotOptions{Now: now})
	if len(hotspots) != 2 {
		t.Fatalf("hotspots = %d", len(hotspots))
	}
	hot := hotspots[0]
	if hot.File != "pay/client.go" {
		t.Fatalf("ranking is wrong: %+v", hotspots)
	}
	if hot.Grade != "🔥" {
		t.Fatalf("grade = %s for score %.1f", hot.Grade, hot.Score)
	}
	// The four components must add up to the score, exactly. The arithmetic
	// being checkable by hand is the point of fixing the weights.
	sum := hot.ErrorScore + hot.LatencyScore + hot.FrequencyScore + hot.ChangeScore
	if round1(sum) != hot.Score {
		t.Fatalf("components %.2f do not sum to the score %.2f", sum, hot.Score)
	}
	if hot.ErrorScore <= 35 || hot.ErrorScore > WeightError {
		t.Fatalf("error concentration = %.2f", hot.ErrorScore)
	}
	if hot.ChangeScore <= 19 {
		t.Fatalf("a change two hours old should score almost the full weight: %.2f", hot.ChangeScore)
	}
	// An eight-month-old change contributes nothing worth reading.
	if hotspots[1].ChangeScore > 1 {
		t.Fatalf("stale change scored %.2f", hotspots[1].ChangeScore)
	}
	if hotspots[1].Grade == "🔥" {
		t.Fatalf("a location with no errors graded hot: %+v", hotspots[1])
	}
}

func deployInput() RegressionInput {
	deployed := time.Date(2026, 9, 6, 10, 40, 0, 0, time.UTC)
	return RegressionInput{
		Service: "orders", Version: "v2.8.1", Commit: "deadbeef",
		DeployedAt: deployed,
		FirstBadAt: deployed.Add(2 * time.Minute),
		Deltas: []MetricDelta{
			Delta("error_rate", 0.2, 18.3),
			Delta("p99_ms", 210, 1100),
		},
		Hunks: []Hunk{{File: "pay/client.go", NewStart: 180, NewLines: 10}},
		Hotspots: []Hotspot{{
			LocationStats: LocationStats{File: "pay/client.go", Line: 184}, Score: 88, Grade: "🔥",
		}},
	}
}

func TestDeploymentRegressionHighConfidence(t *testing.T) {
	out := CorrelateDeployment(deployInput())
	if out.Grade != RegressionHigh {
		t.Fatalf("grade = %s, score %.1f, reasons %v", out.Grade, out.Score, out.Reasons)
	}
	if len(out.ChangedHotspots) != 1 {
		t.Fatalf("changed hotspots = %+v", out.ChangedHotspots)
	}
	if out.TimeDeltaSeconds != 120 {
		t.Fatalf("time delta = %v", out.TimeDeltaSeconds)
	}
	if out.Summary == "" || len(out.Reasons) < 3 {
		t.Fatalf("thin explanation: %+v", out)
	}
}

// The product spec is explicit: a changed line is not the cause without
// runtime evidence beneath it.
func TestChangedCodeWithoutRuntimeEvidenceIsNotBlamed(t *testing.T) {
	input := deployInput()
	input.Hotspots = []Hotspot{{LocationStats: LocationStats{File: "user/service.go", Line: 12}, Score: 60}}
	out := CorrelateDeployment(input)
	if out.CodeScore != 0 {
		t.Fatalf("code score = %.1f for a diff that touches no hotspot", out.CodeScore)
	}
	if out.Grade == RegressionHigh {
		t.Fatalf("graded high on timing alone: %+v", out)
	}
}

func TestFailurePredatingTheDeploymentEndsTheAnalysis(t *testing.T) {
	input := deployInput()
	input.FirstBadAt = input.DeployedAt.Add(-10 * time.Minute)
	out := CorrelateDeployment(input)
	if out.Grade != RegressionNone || out.Score != 0 {
		t.Fatalf("a failure that predates the deploy was correlated: %+v", out)
	}
	if len(out.ChangedHotspots) != 0 {
		t.Fatal("hotspot intersection was computed for an impossible cause")
	}
}

func TestCombineNeedsBothSidesForHighConfidence(t *testing.T) {
	hotspots := []Hotspot{{
		LocationStats: LocationStats{File: "pay/client.go", Line: 184, Function: "Charge", Errors: 18392},
		Score:         88, Explanation: "18392 of the window's errors",
	}}
	findings := []Finding{{
		ID: "x", RuleID: "RULE-001", Rule: "HTTP call without explicit timeout",
		Severity: SeverityHigh, File: "pay/client.go", Line: 184, Function: "Charge",
	}}
	hunks := []Hunk{{File: "pay/client.go", NewStart: 180, NewLines: 10}}

	combined := Combine(hotspots, findings, hunks)
	if len(combined) != 1 {
		t.Fatalf("combined = %+v", combined)
	}
	if combined[0].Confidence != ConfidenceHigh || !combined[0].Changed {
		t.Fatalf("static + runtime + git should be high: %+v", combined[0])
	}
	if len(combined[0].Evidence) < 3 {
		t.Fatalf("evidence = %v", combined[0].Evidence)
	}

	// The same static finding with nothing executing it stays low.
	quiet := Combine(nil, findings, nil)
	if quiet[0].Confidence != ConfidenceLow {
		t.Fatalf("a static-only finding graded %s", quiet[0].Confidence)
	}
}

func TestProveUsesOnlyMeasuredEvidence(t *testing.T) {
	proof := Prove(ProofInput{
		File: "PaymentClient.java", Line: 184, Function: "call",
		Executions: 81292, Failures: 18392, Timeouts: 18392,
		LocalTimeoutMS: 3000, DependencyP99MS: 4100, FailedTraceShare: 0.92,
	})
	if !proof.Proven {
		t.Fatalf("proof not established: %+v", proof)
	}
	if proof.FailureRate < 22 || proof.FailureRate > 23 {
		t.Fatalf("failure rate = %.2f", proof.FailureRate)
	}
	if len(proof.Measurements) < 6 {
		t.Fatalf("measurements = %+v", proof.Measurements)
	}

	// Nothing executed it: there is nothing to prove, and the engine says so
	// rather than concluding anyway.
	quiet := Prove(ProofInput{File: "a.go", Line: 1})
	if quiet.Proven {
		t.Fatalf("proved something about an unexecuted location: %+v", quiet)
	}
}

func TestCodePathScoresEveryHop(t *testing.T) {
	git := testTree()
	index, _ := NewIndexer(git).Index(context.Background(), validRepo(), "")
	lookup := NewLookup(index)
	route, ok := lookup.Route("GET", "/api/orders/{id}")
	if !ok {
		t.Fatal("route not found")
	}
	hotspots := []Hotspot{
		{LocationStats: LocationStats{File: "internal/pay/client.go", Line: 4, Function: "Charge"}, Score: 96},
		{LocationStats: LocationStats{File: "internal/api/routes.go", Line: 7, Function: "getOrder"}, Score: 10},
	}
	steps := CodePath(lookup, route, hotspots)
	if len(steps) < 3 {
		t.Fatalf("path = %+v", steps)
	}
	if steps[0].Symbol != "getOrder" {
		t.Fatalf("path does not start at the handler: %+v", steps)
	}
	worst := steps[0]
	for _, step := range steps {
		if step.Score > worst.Score {
			worst = step
		}
	}
	if worst.Symbol != "Charge" {
		t.Fatalf("most suspicious step = %+v", worst)
	}
}
