package model

import (
	"testing"
	"time"
)

func release(version string, firstSeen time.Time, ops ...ReleaseOperation) Release {
	return Release{Version: version, FirstSeen: firstSeen, Operations: ops}
}

func TestDeployPairNamesBothBuildsWhenTheTelemetryHasThem(t *testing.T) {
	at := time.Date(2026, 10, 16, 12, 0, 0, 0, time.UTC)
	change := ChangeEvent{ID: 7, Kind: ChangeDeploy, Service: "checkout", Version: "v2", PreviousVersion: "v1", OccurredAt: at}
	releases := []Release{release("v2", at), release("v0", at.Add(-48*time.Hour)), release("v1", at.Add(-24*time.Hour))}

	base, target, ok := DeployPair(change, releases)
	if !ok || base.Version != "v1" || target.Version != "v2" {
		t.Fatalf("pair = %s → %s (%v), want v1 → v2", base.Version, target.Version, ok)
	}
}

func TestDeployPairFallsBackToTheBuildBeforeIt(t *testing.T) {
	// The pipeline did not say what it replaced: the build that served most
	// recently before the deploy is the one it replaced.
	at := time.Date(2026, 10, 16, 12, 0, 0, 0, time.UTC)
	change := ChangeEvent{Kind: ChangeDeploy, Version: "v2", OccurredAt: at}
	releases := []Release{release("v2", at), release("v1", at.Add(-time.Hour)), release("v0", at.Add(-48*time.Hour))}

	base, _, ok := DeployPair(change, releases)
	if !ok || base.Version != "v1" {
		t.Fatalf("base = %s (%v), want v1", base.Version, ok)
	}
}

func TestDeployPairNeedsTheNewBuildInTheTelemetry(t *testing.T) {
	// A service that sends no service.version is split by time instead; the
	// caller learns that from ok=false.
	change := ChangeEvent{Kind: ChangeDeploy, Version: "v2", PreviousVersion: "v1"}
	if _, _, ok := DeployPair(change, []Release{release("", time.Time{})}); ok {
		t.Fatal("a pair was found in telemetry without versions")
	}
	if _, _, ok := DeployPair(ChangeEvent{Kind: ChangeDeploy}, []Release{release("v2", time.Time{}), release("v1", time.Time{})}); ok {
		t.Fatal("a pair was found for a deploy that named no version")
	}
}

func TestSummarizeVerdictKeepsTheWorstOperations(t *testing.T) {
	ops := make([]OperationComparison, 0, 30)
	for i := 0; i < 30; i++ {
		ops = append(ops, OperationComparison{Name: "op", Verdict: ReleaseUnchanged})
	}
	comparison := ReleaseComparison{Base: "v1", Target: "v2", Verdict: ReleaseRegressed, Operations: ops}
	got := NewDeployVerdict(ChangeEvent{ID: 3, Service: "checkout"}, DeployByVersion, comparison, time.Unix(0, 0))
	if got.ChangeID != 3 || got.Method != DeployByVersion || len(got.Operations) != maxVerdictOperations {
		t.Fatalf("verdict = %+v", got)
	}
}
