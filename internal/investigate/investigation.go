// Package investigate runs the whole causal pipeline once and stores what it
// concluded.
//
// internal/causal holds the arithmetic and does no I/O; this package is what
// reads the stores, feeds them in the right order, and turns the result into
// the one document an incident page renders. The split is what makes the ten
// failure scenarios testable without a database: everything that decides
// anything is in causal, and everything here is plumbing.
//
// The pipeline is fixed and its order is the design:
//
//	counts, coverage, resources, issues   what the window holds
//	→ topology                             who calls whom
//	→ events                               spans, anomalies and deploys, one vocabulary
//	→ first bad event                      where to start
//	→ causal graph                         how it spread
//	→ blast radius                         what it reached
//	→ root cause scoring                   which component, and why
//	→ severity, playbooks, explanation     what to do about it
package investigate

import (
	"encoding/json"
	"time"

	"github.com/helios-io/helios/internal/causal"
	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/playbook"
)

// Engine version. It is stored with every investigation, because a conclusion
// computed by different arithmetic is a different conclusion and one that
// cannot say which arithmetic produced it is not auditable. Bump it whenever a
// weight, a threshold or a rule changes.
const EngineVersion = "phase19.1"

// Sources an investigation can come from.
const (
	SourceWorker    = "worker"
	SourceManual    = "manual"
	SourceDetection = "detection"
)

// Investigation is the whole answer, in the order the incident page reads it.
//
// It is one document rather than a set of tables because it is read whole,
// because it is a snapshot of an argument rather than live data, and because
// nothing queries inside it — the cross-incident questions are answered by the
// links table beside it.
type Investigation struct {
	ID          int64           `json:"id,omitempty"`
	IncidentID  int64           `json:"incident_id,omitempty"`
	Range       model.TimeRange `json:"range"`
	Environment string          `json:"environment,omitempty"`
	Engine      string          `json:"engine"`
	Source      string          `json:"source"`
	ComputedAt  time.Time       `json:"computed_at"`

	// RootCause is the leading candidate, and Candidates is the ranked list it
	// leads. Both are served: an operator who disagrees with the first needs
	// the second without asking again.
	RootCause  *model.RootCauseCandidate  `json:"root_cause,omitempty"`
	Candidates []model.RootCauseCandidate `json:"candidates"`
	Weights    causal.Weights             `json:"weights"`

	Explanation model.Explanation      `json:"explanation"`
	FirstBad    *causal.FirstBadResult `json:"first_bad_event,omitempty"`
	Graph       model.CausalGraph      `json:"causal_graph"`
	Blast       model.BlastRadius      `json:"blast_radius"`
	Severity    model.IncidentSeverity `json:"severity"`

	// Timeline is every event that went into the analysis, in order. It is the
	// evidence the rest of the document is derived from, so it ships with it.
	Timeline    []model.SignalEvent `json:"timeline"`
	Issues      []model.Issue       `json:"issues"`
	Anomalies   []model.Anomaly     `json:"anomalies"`
	Deployments []model.ChangeEvent `json:"deployments"`
	// Statements are the database statements that moved against their own
	// history, costliest first.
	Statements  []model.StatementFinding `json:"statements,omitempty"`
	DNA         []model.ServiceDNA       `json:"service_dna,omitempty"`
	Predictions []model.Prediction       `json:"predictions,omitempty"`
	Playbooks   []playbook.Playbook      `json:"playbooks"`
	Similar     []model.SimilarIncident  `json:"similar_incidents,omitempty"`

	// TraceSamples are representative failing traces, so the page can offer
	// "open one of these" rather than a search the operator has to compose.
	TraceSamples []string `json:"trace_samples,omitempty"`

	// Notes explain a thin answer: no topology observed, no change log, no
	// resource metrics. Silence would read as "nothing was wrong", which is a
	// different and much more misleading claim.
	Notes []string `json:"notes,omitempty"`
}

// RootComponent is the leading candidate's component, or empty.
func (i Investigation) RootComponent() string {
	if i.RootCause == nil {
		return ""
	}
	return i.RootCause.Component
}

// RootScore is the leading candidate's score, or zero.
func (i Investigation) RootScore() float64 {
	if i.RootCause == nil {
		return 0
	}
	return i.RootCause.Score
}

// FirstBadAt is when the incident actually started, which is rarely when the
// alert fired.
func (i Investigation) FirstBadAt() *time.Time {
	if i.FirstBad == nil {
		return nil
	}
	at := i.FirstBad.Event.Timestamp
	return &at
}

// PlaybookID is the best-matching playbook, or empty.
func (i Investigation) PlaybookID() string {
	if len(i.Playbooks) == 0 {
		return ""
	}
	return i.Playbooks[0].ID
}

// Document renders the investigation for storage.
func (i Investigation) Document() (json.RawMessage, error) { return json.Marshal(i) }

// Link is one cross-investigation reference, which is how "which incidents did
// this deploy cause" is an index lookup rather than a scan through JSONB.
type Link struct {
	Kind      string  `json:"kind"`
	Reference string  `json:"reference"`
	Weight    float64 `json:"weight"`
}

// Link kinds, matching the CHECK constraint on investigation_links.kind.
const (
	LinkFingerprint = "fingerprint"
	LinkDeployment  = "deployment"
	LinkService     = "service"
	LinkDependency  = "dependency"
	LinkPlaybook    = "playbook"
)

// Links extracts the references worth indexing.
//
// The weights are the point: the root component's link is worth more than a
// service that appeared once in the blast radius, and similarity ranking reads
// them. Without the weight, every incident that touched the gateway would look
// like every other incident that touched the gateway.
func (i Investigation) Links() []Link {
	links := make([]Link, 0, 16)
	seen := map[string]bool{}
	add := func(kind, reference string, weight float64) {
		if reference == "" {
			return
		}
		key := kind + "\x00" + reference
		if seen[key] {
			return
		}
		seen[key] = true
		links = append(links, Link{Kind: kind, Reference: reference, Weight: weight})
	}

	if i.RootCause != nil {
		add(LinkService, i.RootCause.Component, 3)
		if i.RootCause.Kind == model.NodeInfrastructure {
			add(LinkDependency, i.RootCause.Component, 3)
		}
	}
	for _, service := range i.Blast.Services {
		add(LinkService, service, 1)
	}
	for _, dependency := range i.Blast.Dependencies {
		add(LinkDependency, dependency, 2)
	}
	for n, issue := range i.Issues {
		// The dominant issue is the one that identifies the incident; the tail
		// is context.
		weight := 1.0
		if n == 0 {
			weight = 3
		}
		add(LinkFingerprint, issue.Fingerprint, weight)
	}
	for _, deployment := range i.Deployments {
		add(LinkDeployment, deployment.Label(), 2)
	}
	if id := i.PlaybookID(); id != "" {
		add(LinkPlaybook, id, 2)
	}
	return links
}

// Features reduces the investigation to what similarity compares.
func (i Investigation) Features(title, rootCause, resolution string, startedAt time.Time, resolvedAt *time.Time) causal.IncidentFeatures {
	features := causal.IncidentFeatures{
		IncidentID:    i.IncidentID,
		Title:         title,
		RootComponent: i.RootComponent(),
		Services:      i.Blast.Services,
		ChainLabels:   i.Graph.ChainLabels,
		RootCause:     rootCause,
		Resolution:    resolution,
		StartedAt:     startedAt,
		ResolvedAt:    resolvedAt,
	}
	if i.RootCause != nil && i.RootCause.Kind == model.NodeInfrastructure {
		features.Dependency = i.RootCause.Component
	}
	for _, issue := range i.Issues {
		features.Fingerprints = append(features.Fingerprints, issue.Fingerprint)
	}
	for _, anomaly := range i.Anomalies {
		features.MetricSignature = append(features.MetricSignature, anomaly.Metric+":"+directionOf(anomaly))
	}
	features.DeploymentRelated = len(i.Deployments) > 0
	return features
}

func directionOf(a model.Anomaly) string {
	if a.Current >= a.Baseline {
		return "up"
	}
	return "down"
}
