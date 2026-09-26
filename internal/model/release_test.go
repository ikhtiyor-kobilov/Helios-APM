package model

import (
	"strings"
	"testing"
	"time"
)

func op(name string, calls, errors uint64, p95 time.Duration) ReleaseOperation {
	return ReleaseOperation{Name: name, RED: RED{
		Calls: calls, Errors: errors, ErrorRate: ErrorRatio(errors, calls),
		Latency: Quantiles{P95: uint64(p95)},
	}}
}

func TestCompareReleasesFindsTheOneOperationThatGotWorse(t *testing.T) {
	base := Release{Version: "v1", Operations: []ReleaseOperation{
		op("GET /cart", 1000, 1, 40*time.Millisecond),
		op("POST /checkout", 500, 1, 200*time.Millisecond),
	}}
	target := Release{Version: "v2", Operations: []ReleaseOperation{
		op("GET /cart", 1000, 1, 42*time.Millisecond),
		op("POST /checkout", 500, 40, 210*time.Millisecond),
	}}

	got := CompareReleases(base, target)
	if got.Verdict != ReleaseRegressed {
		t.Fatalf("verdict = %s, want regressed: one endpoint failing 8%% is a bad build", got.Verdict)
	}
	first := got.Operations[0]
	if first.Name != "POST /checkout" || first.Verdict != ReleaseRegressed {
		t.Fatalf("first = %+v, want the regressed operation ranked first", first)
	}
	if len(first.Reasons) != 1 || !strings.Contains(first.Reasons[0], "8.00%") || !strings.Contains(first.Reasons[0], "0.20%") {
		t.Errorf("reasons = %v, want both numbers", first.Reasons)
	}
	if got.Operations[1].Verdict != ReleaseUnchanged {
		t.Errorf("GET /cart = %s, want unchanged for 40ms → 42ms", got.Operations[1].Verdict)
	}
}

func TestCompareReleasesLatency(t *testing.T) {
	slow := CompareReleases(
		Release{Operations: []ReleaseOperation{op("q", 100, 0, 100*time.Millisecond)}},
		Release{Operations: []ReleaseOperation{op("q", 100, 0, 300*time.Millisecond)}},
	)
	if slow.Verdict != ReleaseRegressed || !strings.Contains(slow.Operations[0].Reasons[0], "300ms") {
		t.Fatalf("100ms → 300ms: %+v", slow)
	}

	// Doubling from 3ms to 6ms is nobody's regression.
	tiny := CompareReleases(
		Release{Operations: []ReleaseOperation{op("q", 100, 0, 3*time.Millisecond)}},
		Release{Operations: []ReleaseOperation{op("q", 100, 0, 6*time.Millisecond)}},
	)
	if tiny.Verdict != ReleaseUnchanged {
		t.Fatalf("3ms → 6ms = %s, want unchanged", tiny.Verdict)
	}

	faster := CompareReleases(
		Release{Operations: []ReleaseOperation{op("q", 100, 0, 300*time.Millisecond)}},
		Release{Operations: []ReleaseOperation{op("q", 100, 0, 100*time.Millisecond)}},
	)
	if faster.Verdict != ReleaseImproved {
		t.Fatalf("300ms → 100ms = %s, want improved", faster.Verdict)
	}
}

func TestCompareReleasesRefusesToJudgeASmallSample(t *testing.T) {
	got := CompareReleases(
		Release{Operations: []ReleaseOperation{op("q", 1000, 0, 10*time.Millisecond)}},
		Release{Operations: []ReleaseOperation{op("q", 9, 9, time.Second)}},
	)
	if got.Verdict != ReleaseTooLittle {
		t.Fatalf("verdict = %s, want insufficient from nine calls", got.Verdict)
	}
}

func TestCompareReleasesListsOperationsOnlyOneBuildServed(t *testing.T) {
	got := CompareReleases(
		Release{Operations: []ReleaseOperation{op("old", 100, 0, time.Millisecond), op("both", 100, 0, time.Millisecond)}},
		Release{Operations: []ReleaseOperation{op("new", 100, 50, time.Second), op("both", 100, 0, time.Millisecond)}},
	)
	if got.Verdict != ReleaseUnchanged {
		t.Fatalf("verdict = %s: a new endpoint cannot regress against one that did not exist", got.Verdict)
	}
	if len(got.Operations) != 3 {
		t.Fatalf("operations = %d, want old, new and both", len(got.Operations))
	}
	for _, o := range got.Operations {
		if o.Name == "new" && (o.Base != nil || o.Target == nil) {
			t.Errorf("new = %+v, want a target side only", o)
		}
	}
}
