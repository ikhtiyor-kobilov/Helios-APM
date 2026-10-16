package model

import "time"

// A deploy verdict is the release comparison taken without being asked.
//
// The releases page answers "did the deploy make it worse" for whoever opens
// it, and the deploy that needed the question is the one nobody opened it for.
// A verdict is that comparison made once, a fixed time after every deploy,
// and kept beside the change event so the timeline says how each one went.

// DeployMethod says what the two sides of a verdict were.
type DeployMethod string

const (
	// DeployByVersion compared the new build with the one it replaced, by
	// service.version: the cleanest answer, untouched by traffic moving
	// between the two during the rollout.
	DeployByVersion DeployMethod = "version"
	// DeployByTime compared the half hour before the deploy with the minutes
	// after it, for a service that sends no version. It is weaker — a traffic
	// shift at the same moment reads as the deploy — and is labelled so.
	DeployByTime DeployMethod = "time"
)

// The two sides of a by-time verdict, as named in its comparison.
const (
	DeployBefore = "before"
	DeployAfter  = "after"
)

// maxVerdictOperations bounds what a verdict keeps. It is read for its worst
// rows, which CompareReleases already ranks first.
const maxVerdictOperations = 10

// DeployVerdict is one deploy, judged.
type DeployVerdict struct {
	ChangeID    int64                 `json:"change_id"`
	Service     string                `json:"service"`
	Environment string                `json:"environment"`
	Verdict     ReleaseVerdict        `json:"verdict"`
	Method      DeployMethod          `json:"method"`
	Base        string                `json:"base"`
	Target      string                `json:"target"`
	Operations  []OperationComparison `json:"operations"`
	JudgedAt    time.Time             `json:"judged_at"`
}

// NewDeployVerdict keeps a comparison as the verdict on a change.
func NewDeployVerdict(change ChangeEvent, method DeployMethod, c ReleaseComparison, at time.Time) DeployVerdict {
	ops := c.Operations
	if len(ops) > maxVerdictOperations {
		ops = ops[:maxVerdictOperations]
	}
	if ops == nil {
		ops = []OperationComparison{}
	}
	return DeployVerdict{
		ChangeID: change.ID, Service: change.Service, Environment: change.Environment,
		Verdict: c.Verdict, Method: method, Base: c.Base, Target: c.Target,
		Operations: ops, JudgedAt: at,
	}
}

// DeployPair finds the deploy's two builds among a window's releases: the
// version it shipped, and the version it says it replaced or, failing that,
// the build that was serving most recently before it. ok is false when the
// telemetry does not carry the shipped version, and the caller compares by
// time instead.
func DeployPair(change ChangeEvent, releases []Release) (base, target Release, ok bool) {
	if change.Version == "" {
		return Release{}, Release{}, false
	}
	var found bool
	for _, r := range releases {
		if r.Version == change.Version {
			target, found = r, true
		}
	}
	if !found {
		return Release{}, Release{}, false
	}
	if change.PreviousVersion != "" {
		for _, r := range releases {
			if r.Version == change.PreviousVersion {
				return r, target, true
			}
		}
	}
	var best *Release
	for i := range releases {
		r := &releases[i]
		if r.Version == "" || r.Version == change.Version {
			continue
		}
		if best == nil || r.FirstSeen.After(best.FirstSeen) {
			best = r
		}
	}
	if best == nil {
		return Release{}, Release{}, false
	}
	return *best, target, true
}
