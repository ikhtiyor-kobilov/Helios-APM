package model

import (
	"fmt"
	"sort"
	"time"
)

// Releases: the same service, one build against another.
//
// "Did the deploy make it worse" is asked after every deploy, and a service
// chart answers it badly: traffic moved between the two builds over minutes,
// so the chart is a blend of both. Grouping by service.version separates them
// again, and comparing operation by operation says where — a p95 that rose on
// one endpoint is invisible in the service's average.

// Release is one build of a service as the window saw it.
type Release struct {
	Version   string    `json:"version"`
	FirstSeen time.Time `json:"first_seen"`
	LastSeen  time.Time `json:"last_seen"`
	RED
	Operations []ReleaseOperation `json:"operations"`
}

// ReleaseOperation is one operation's RED under one build.
type ReleaseOperation struct {
	Name string `json:"name"`
	RED
}

// ReleaseFilter selects one service's builds.
type ReleaseFilter struct {
	Range       TimeRange
	Service     string
	Environment string
	// SplitAt, when set, groups by the side of this instant a minute fell on
	// instead of by build: "before" and "after" a deploy, for a service that
	// sends no service.version.
	SplitAt time.Time
}

// ReleaseVerdict is the comparison's answer in one word.
type ReleaseVerdict string

const (
	ReleaseRegressed ReleaseVerdict = "regressed"
	ReleaseImproved  ReleaseVerdict = "improved"
	ReleaseUnchanged ReleaseVerdict = "unchanged"
	// ReleaseTooLittle means one side carried too few calls to judge. Saying
	// so beats a verdict drawn from nine requests.
	ReleaseTooLittle ReleaseVerdict = "insufficient"
)

// ReleaseComparison is a target build measured against a base build.
type ReleaseComparison struct {
	Base       string                `json:"base"`
	Target     string                `json:"target"`
	Verdict    ReleaseVerdict        `json:"verdict"`
	Operations []OperationComparison `json:"operations"`
}

// OperationComparison is one operation on both builds.
type OperationComparison struct {
	Name    string         `json:"name"`
	Base    *RED           `json:"base,omitempty"`
	Target  *RED           `json:"target,omitempty"`
	Verdict ReleaseVerdict `json:"verdict"`
	// Reasons are the measured differences behind the verdict, each a fact
	// with both numbers in it.
	Reasons []string `json:"reasons,omitempty"`
}

// The bar a difference has to clear to be called one. Both halves of each
// test must hold: a relative change alone flags 0.01% → 0.03%, an absolute one
// alone misses a p95 that doubled from 5ms.
const (
	// minReleaseCalls is the smallest sample either side may have.
	minReleaseCalls = 30
	// Error rate: at least half a point worse and half again as bad.
	errorRateDeltaFloor = 0.005
	errorRateRatio      = 1.5
	// Latency: p95 at least 30% slower and 20ms slower.
	latencyRatio      = 1.3
	latencyDeltaFloor = uint64(20 * time.Millisecond)
)

// CompareReleases measures target against base, operation by operation.
//
// The build's verdict is its worst operation's: one endpoint that doubled is a
// regression whatever the others did. An operation only one build served is
// listed without a verdict of its own, because a new endpoint cannot be
// slower than one that did not exist.
func CompareReleases(base, target Release) ReleaseComparison {
	out := ReleaseComparison{Base: base.Version, Target: target.Version, Verdict: ReleaseTooLittle}

	byName := map[string]*OperationComparison{}
	order := []string{}
	get := func(name string) *OperationComparison {
		if c, ok := byName[name]; ok {
			return c
		}
		c := &OperationComparison{Name: name, Verdict: ReleaseTooLittle}
		byName[name] = c
		order = append(order, name)
		return c
	}
	for _, op := range base.Operations {
		red := op.RED
		get(op.Name).Base = &red
	}
	for _, op := range target.Operations {
		red := op.RED
		get(op.Name).Target = &red
	}

	judged := false
	regressed, improved := false, false
	for _, name := range order {
		c := byName[name]
		if c.Base == nil || c.Target == nil {
			continue
		}
		c.Verdict, c.Reasons = compareRED(*c.Base, *c.Target)
		switch c.Verdict {
		case ReleaseRegressed:
			regressed, judged = true, true
		case ReleaseImproved:
			improved, judged = true, true
		case ReleaseUnchanged:
			judged = true
		}
	}

	switch {
	case regressed:
		out.Verdict = ReleaseRegressed
	case improved:
		out.Verdict = ReleaseImproved
	case judged:
		out.Verdict = ReleaseUnchanged
	}

	rank := map[ReleaseVerdict]int{ReleaseRegressed: 0, ReleaseImproved: 1, ReleaseUnchanged: 2, ReleaseTooLittle: 3}
	out.Operations = make([]OperationComparison, 0, len(order))
	for _, name := range order {
		out.Operations = append(out.Operations, *byName[name])
	}
	sort.SliceStable(out.Operations, func(i, j int) bool {
		a, b := out.Operations[i], out.Operations[j]
		if rank[a.Verdict] != rank[b.Verdict] {
			return rank[a.Verdict] < rank[b.Verdict]
		}
		return callsOf(a) > callsOf(b)
	})
	return out
}

func callsOf(c OperationComparison) uint64 {
	var n uint64
	if c.Base != nil {
		n += c.Base.Calls
	}
	if c.Target != nil {
		n += c.Target.Calls
	}
	return n
}

// compareRED judges one operation. Worse in anything is worse overall; better
// is only claimed when nothing got worse.
func compareRED(base, target RED) (ReleaseVerdict, []string) {
	if base.Calls < minReleaseCalls || target.Calls < minReleaseCalls {
		return ReleaseTooLittle, nil
	}

	var worse, better []string

	switch {
	case exceeds(target.ErrorRate, base.ErrorRate, errorRateRatio, errorRateDeltaFloor):
		worse = append(worse, fmt.Sprintf("failing %s of calls, was %s", pct(target.ErrorRate), pct(base.ErrorRate)))
	case exceeds(base.ErrorRate, target.ErrorRate, errorRateRatio, errorRateDeltaFloor):
		better = append(better, fmt.Sprintf("failing %s of calls, was %s", pct(target.ErrorRate), pct(base.ErrorRate)))
	}

	bp, tp := base.Latency.P95, target.Latency.P95
	switch {
	case bp > 0 && float64(tp) >= float64(bp)*latencyRatio && tp-bp >= latencyDeltaFloor:
		worse = append(worse, fmt.Sprintf("p95 %s, was %s", time.Duration(tp).Round(time.Millisecond), time.Duration(bp).Round(time.Millisecond)))
	case tp > 0 && float64(bp) >= float64(tp)*latencyRatio && bp-tp >= latencyDeltaFloor:
		better = append(better, fmt.Sprintf("p95 %s, was %s", time.Duration(tp).Round(time.Millisecond), time.Duration(bp).Round(time.Millisecond)))
	}

	switch {
	case len(worse) > 0:
		return ReleaseRegressed, worse
	case len(better) > 0:
		return ReleaseImproved, better
	}
	return ReleaseUnchanged, nil
}

func exceeds(now, before, ratio, floor float64) bool {
	return now-before >= floor && (before == 0 || now >= before*ratio)
}

func pct(f float64) string { return fmt.Sprintf("%.2f%%", f*100) }
