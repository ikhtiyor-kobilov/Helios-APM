// Package playbook turns evidence into the next things to check.
//
// It is a rules engine and nothing else: each playbook has a predicate over
// measurements, and a predicate that matches produces a fixed list of
// diagnostic and remediation steps. No text is invented, so the same evidence
// always produces the same advice, and advice that is wrong is a rule with a
// line number rather than a sampling artefact.
//
// It generates no commands and runs nothing. An observability platform that
// can run shell commands on the hosts it monitors is a far more interesting
// target than one that cannot.
package playbook

import (
	"sort"

	"github.com/sirius-io/sirius/internal/model"
)

// Playbook identifiers. They are stable strings rather than an enum because
// they are stored on an incident, quoted in a postmortem and matched against
// past incidents; a renumbering would silently rewrite history.
const (
	DBPoolExhaustion  = "DB_POOL_EXHAUSTION"
	DependencyTimeout = "DEPENDENCY_TIMEOUT"
	CacheLatency      = "CACHE_LATENCY"
	QueueLag          = "QUEUE_LAG"
	HTTP5xxSpike      = "HTTP_5XX_SPIKE"
	ConnectionRefused = "CONNECTION_REFUSED"
	HighP99Latency    = "HIGH_P99_LATENCY"
	MemoryPressure    = "MEMORY_PRESSURE"
	CPUSaturation     = "CPU_SATURATION"
	DiskPressure      = "DISK_PRESSURE"
	RetryStorm        = "RETRY_STORM"
	SlowQuery         = "SLOW_QUERY"
	// DeployRegression is the one pattern whose evidence is not a measurement
	// of the system but of a change to it: the numbers moved, and a deploy
	// landed immediately before they did.
	DeployRegression = "DEPLOYMENT_REGRESSION"
	// QueryAmplification is an N+1: a statement no slower than it was, made
	// many more times per request than it was.
	QueryAmplification = "QUERY_AMPLIFICATION"
	// CacheErrors is a cache answering with errors, which has none of the fixes
	// of a slow cache.
	CacheErrors = "CACHE_ERRORS"
	// BrokerFailure is a broker refusing or failing calls. Nothing about it says
	// consumers are behind, and scaling them fixes nothing.
	BrokerFailure = "BROKER_FAILURE"
	// CPUThrottling is a container stalled against its CPU quota, which can
	// happen at a utilisation the host calls healthy and has a different fix.
	CPUThrottling = "CPU_THROTTLING"
)

// Signals is the flattened evidence a rule reads.
//
// Every field is a measurement somebody could check by hand. There is
// deliberately no free-text field: a rule that matched on a substring of a log
// body would fire on a message that merely mentioned the word.
type Signals struct {
	Service string
	// Caller is a service seen calling a dependency, which is where the calls to
	// that dependency are measured from when the dependency is the root cause.
	Caller      string
	Component   string
	Dependency  string
	Environment string
	// ConnectionType is the observed edge kind — db, cache, messaging, http,
	// grpc — which is what separates a slow database from a slow cache when
	// both look like a slow dependency.
	ConnectionType string
	// DBSystem is the database's db.system, when known.
	DBSystem string
	// MessagingSystem is the broker's messaging.system, when known.
	MessagingSystem string
	// Counts of the event types seen in the incident window.
	EventCounts map[model.EventType]int

	ErrorRate         float64
	BaselineErrorRate float64
	// LatencyRatio is the worst latency anomaly over its baseline: of anything,
	// not of a particular dependency. 1 is unchanged.
	LatencyRatio float64
	// DBLatencyRatio and CacheLatencyRatio are those dependencies' own p99 over
	// their baseline. Zero means unmeasured. A rule about a slow database reads
	// these: a service slow for another reason says nothing about its database.
	DBLatencyRatio    float64
	CacheLatencyRatio float64
	// P99NS is the measured p99 of the dependency being judged, or of the
	// service when no dependency is named. Zero means unmeasured.
	P99NS uint64
	// TimeoutNS is the client's configured timeout, when the telemetry carried
	// it. Zero means unknown, and the rules that need it say so.
	TimeoutNS uint64

	// PoolUtilisation and WaitingConnections are the two numbers that separate
	// "the database is slow" from "we ran out of connections to it", which
	// have entirely different fixes.
	PoolUtilisation    float64
	WaitingConnections int

	QueueLagSeconds float64
	// QueueLagMessages is lag reported as a count of messages. It is a separate
	// number because 60 messages and 60 seconds have nothing to do with each other.
	QueueLagMessages float64
	CacheHitRatio    float64

	CPU    float64
	Memory float64
	Disk   float64
	// CPUThrottled is the share of scheduling periods a container spent
	// stalled against its CPU quota.
	CPUThrottled float64

	// RetryRatio is retried requests over first attempts. Above one, the
	// system is generating more load than its callers asked for.
	RetryRatio float64
	// HTTP5xxShare is the fraction of responses in the 5xx class.
	HTTP5xxShare float64

	DeploymentRelated bool
	// DeploymentLeadSeconds is how long before the first bad event the nearest
	// deploy landed. Positive means the deploy came first, which is the only
	// ordering that can support a regression; zero means unknown, and negative
	// means the deploy followed the failure and cannot have caused it.
	DeploymentLeadSeconds float64
	// DeploymentVersion and DeploymentPrevious are what to compare.
	DeploymentVersion  string
	DeploymentPrevious string
	// DeploymentCommit is the revision the version was built from, when the
	// change carried one.
	DeploymentCommit string
	// SlowQueries is how many statements exceeded the slow threshold.
	SlowQueries int
	// AmplifiedStatement is the costliest statement on the component now made
	// several times as often per request as in the baseline. Empty when none.
	AmplifiedStatement string
	// Statement is the costliest statement that moved on the component, in
	// its collapsed shape — a ? where each literal was. Empty when unknown.
	Statement string
}

func (s Signals) count(kind model.EventType) int { return s.EventCounts[kind] }

// Step is one diagnostic or remediation action.
type Step struct {
	Order  int    `json:"order"`
	Action string `json:"action"`
	// Why is what the step would tell you. A checklist without it is a ritual.
	Why string `json:"why,omitempty"`
	// Risk is what taking a remediation step can cost, and is empty on a
	// diagnostic one, which only looks. Anything above low also says what it can
	// break and how to take it back: advice followed in the middle of an outage
	// has to say that before it is followed.
	Risk    Risk   `json:"risk,omitempty"`
	Caution string `json:"caution,omitempty"`
	Undo    string `json:"undo,omitempty"`
}

// Risk is how much a remediation step can cost the running system.
type Risk string

const (
	// RiskLow is a change that goes out with an ordinary release, or that
	// nothing depends on.
	RiskLow Risk = "low"
	// RiskMedium changes the running system and can be taken back.
	RiskMedium Risk = "medium"
	// RiskHigh cannot be fully taken back, or hurts users while it is in force.
	RiskHigh Risk = "high"
)

// Playbook is one matched rule and everything it recommends.
type Playbook struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Condition string `json:"condition"`
	// Confidence is the fraction of the rule's own conditions that matched. It
	// is not a probability that the diagnosis is right; it is how much of the
	// pattern was actually observed.
	Confidence float64  `json:"confidence"`
	Matched    []string `json:"matched"`
	// Checked is how many conditions could be judged at all, so the console can
	// say "1 of 1" rather than let a bare number read as certainty.
	Checked int `json:"checked"`

	Diagnostics []Step `json:"diagnostics"`
	Remediation []Step `json:"remediation"`
	// Verify is the measurement that says the fix worked.
	Verify string `json:"verify"`

	// RelatedMetrics, RelatedLogs and RelatedTraces are queries meant to
	// become links, so a step that says "inspect the pool" is one click rather
	// than a search somebody has to compose under pressure. The console links
	// each metric the service has sent and names the ones it has not; logs and
	// traces are not drawn yet. Metric names are matched
	// exactly downstream, so each must be one an exporter sends
	// (metrics_test.go).
	RelatedMetrics []string `json:"related_metrics,omitempty"`
	RelatedLogs    []string `json:"related_logs,omitempty"`
	RelatedTraces  []string `json:"related_traces,omitempty"`
}

// conditions accumulates a rule's checks.
//
// The distinction it makes is the same one the root-cause scoring makes: a
// condition nobody measured is not a condition that failed. A rule whose
// latency check could not be evaluated is judged on the conditions that could,
// rather than scoring zero on one and being dropped for it.
type conditions struct {
	matched []string
	checked int
	// blocked is set when a defining condition did not hold, which means the
	// rule does not apply at all rather than applying weakly.
	blocked bool
}

// require is a defining condition. A pool playbook without a saturated pool is
// not a weak match, it is the wrong playbook.
func (c *conditions) require(holds bool, why string) {
	if !holds {
		c.blocked = true
		return
	}
	c.checked++
	c.matched = append(c.matched, why)
}

// check is a condition that can always be judged.
func (c *conditions) check(holds bool, why string) {
	c.checked++
	if holds {
		c.matched = append(c.matched, why)
	}
}

// measure is a condition over a measurement that may be absent. An absent one
// leaves the denominator, exactly as an unevaluable scoring term does.
func (c *conditions) measure(measured, holds bool, why string) {
	if !measured {
		return
	}
	c.check(holds, why)
}

func (c *conditions) result() ([]string, int) {
	if c.blocked {
		return nil, 0
	}
	return c.matched, c.checked
}

// rule is one entry in the registry.
type rule struct {
	id        string
	title     string
	condition string
	// match returns the conditions that held and the total it checked, so the
	// confidence is the rule's own arithmetic rather than a number picked to
	// make it rank well.
	match func(Signals) (matched []string, checked int)
	// symptom marks a playbook that describes what the incident looks like
	// rather than what caused it. It ranks after a cause at equal confidence:
	// both are true, and only one of them says what to fix.
	symptom     bool
	diagnostics []Step
	remediation []Step
	verify      string
	metrics     []string
	logs        []string
	traces      []string
}

// minimumConfidence is how much of a pattern must be present before it is
// offered. Half: a playbook that matched one condition out of four is a guess,
// and a wrong playbook costs more time than no playbook.
const minimumConfidence = 0.5

// minimumEvidence is how many judged conditions a full score takes. Conditions
// nobody measured leave the denominator, which is right for a rule with four
// and wrong for a rule left with one: one fact alone is 1 of 1, and printing
// that as complete confidence reads as far more than was seen.
const minimumEvidence = 2

// Match returns the playbooks the evidence supports, best first.
func Match(signals Signals) []Playbook {
	out := make([]Playbook, 0, 4)
	symptom := map[string]bool{}
	for _, r := range registry {
		matched, checked := r.match(signals)
		if checked == 0 || len(matched) == 0 {
			continue
		}
		denominator := checked
		if denominator < minimumEvidence {
			denominator = minimumEvidence
		}
		confidence := float64(len(matched)) / float64(denominator)
		if confidence < minimumConfidence {
			continue
		}

		book := Playbook{
			ID: r.id, Title: r.title, Condition: r.condition,
			Confidence:     round2(confidence),
			Matched:        matched,
			Checked:        checked,
			Diagnostics:    numbered(r.diagnostics),
			Remediation:    numbered(r.remediation),
			Verify:         r.verify,
			RelatedMetrics: r.metrics,
			RelatedLogs:    r.logs,
			RelatedTraces:  r.traces,
		}
		symptom[r.id] = r.symptom
		out = append(out, book)
	}

	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Confidence != out[j].Confidence {
			return out[i].Confidence > out[j].Confidence
		}
		if symptom[out[i].ID] != symptom[out[j].ID] {
			return !symptom[out[i].ID]
		}
		// More conditions held is more evidence for the same confidence.
		if len(out[i].Matched) != len(out[j].Matched) {
			return len(out[i].Matched) > len(out[j].Matched)
		}
		// A stable secondary key, so two equally matched playbooks do not swap
		// places between one refresh and the next.
		return out[i].ID < out[j].ID
	})
	return out
}

func numbered(steps []Step) []Step {
	out := make([]Step, len(steps))
	copy(out, steps)
	for i := range out {
		out[i].Order = i + 1
	}
	return out
}

func round2(v float64) float64 { return float64(int(v*100+0.5)) / 100 }

// IDs lists every playbook this build knows, for a test that asserts the
// registry is complete.
func IDs() []string {
	out := make([]string, 0, len(registry))
	for _, r := range registry {
		out = append(out, r.id)
	}
	sort.Strings(out)
	return out
}
