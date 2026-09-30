// Package playbook turns evidence into the next five things to type.
//
// It is a rules engine and nothing else: each playbook has a predicate over
// measurements, and a predicate that matches produces a fixed list of
// diagnostic steps and a set of generated commands. No text is invented, so
// the same evidence always produces the same advice, and advice that is wrong
// is a rule with a line number rather than a sampling artefact.
//
// The commands are generated and never executed. Every one carries a safety
// grade, the engine refuses to emit the destructive ones at all, and there is
// no code path here that runs anything. An observability platform that can run
// shell commands on the hosts it monitors is a far more interesting target
// than one that cannot, and nothing in incident response needs it: an operator
// with a terminal open is one paste away either way.
package playbook

import (
	"fmt"
	"sort"
	"strings"

	"github.com/helios-io/helios/internal/model"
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
	// CPUThrottling is a container stalled against its CPU quota, which can
	// happen at a utilisation the host calls healthy and has a different fix.
	CPUThrottling = "CPU_THROTTLING"
)

// Safety grades. A command that changes the state of production is not a
// diagnostic, and this engine does not emit one.
const (
	SafetySafe        = "safe"
	SafetyCaution     = "caution"
	SafetyDestructive = "destructive"
)

// Platforms a command can be generated for.
const (
	PlatformDocker     = "docker"
	PlatformKubernetes = "kubernetes"
	PlatformPostgres   = "postgres"
	PlatformMySQL      = "mysql"
	PlatformRedis      = "redis"
	PlatformKafka      = "kafka"
	PlatformRabbitMQ   = "rabbitmq"
	PlatformGit        = "git"
	PlatformShell      = "shell"
)

// Signals is the flattened evidence a rule reads.
//
// Every field is a measurement somebody could check by hand. There is
// deliberately no free-text field: a rule that matched on a substring of a log
// body would fire on a message that merely mentioned the word.
type Signals struct {
	Service     string
	Component   string
	Dependency  string
	Environment string
	// ConnectionType is the observed edge kind — db, cache, messaging, http,
	// grpc — which is what separates a slow database from a slow cache when
	// both look like a slow dependency.
	ConnectionType string
	// DBSystem, when known, picks the dialect of the generated SQL.
	DBSystem string
	// MessagingSystem, when known, picks the broker's CLI. Kafka and RabbitMQ
	// are both "a broker is lagging" and share not one diagnostic command.
	MessagingSystem string
	// Counts of the event types seen in the incident window.
	EventCounts map[model.EventType]int

	ErrorRate         float64
	BaselineErrorRate float64
	// LatencyRatio is current p99 over its baseline. 1 is unchanged.
	LatencyRatio float64
	P99NS        uint64
	// TimeoutNS is the client's configured timeout, when the telemetry carried
	// it. Zero means unknown, and the rules that need it say so.
	TimeoutNS uint64

	// PoolUtilisation and WaitingConnections are the two numbers that separate
	// "the database is slow" from "we ran out of connections to it", which
	// have entirely different fixes.
	PoolUtilisation    float64
	WaitingConnections int

	QueueLagSeconds float64
	CacheHitRatio   float64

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
	// DeploymentVersion and DeploymentPrevious are what to compare, and are
	// substituted into the generated rollback and diff commands.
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

// Target is where the commands should run.
//
// It is discovered from the deployment rather than configured: an instance in
// Kubernetes should not offer `docker compose logs`. Unknown is a valid answer
// and produces the platform-independent commands only.
type Target struct {
	Platform  string
	Namespace string
	// Project is the compose project name, for the docker commands.
	Project string
	// Broker and Group are what the Kafka diagnostics need.
	Broker string
	Group  string
}

// Step is one diagnostic or remediation action.
type Step struct {
	Order  int    `json:"order"`
	Action string `json:"action"`
	// Why is what the step would tell you. A checklist without it is a ritual.
	Why string `json:"why,omitempty"`
}

// Command is a generated diagnostic. It is never run by HELIOS.
type Command struct {
	Label    string `json:"label"`
	Platform string `json:"platform"`
	Command  string `json:"command"`
	Safety   string `json:"safety"`
	// Explanation says what it does, because a command nobody understands is
	// one nobody should paste into a production shell.
	Explanation string `json:"explanation,omitempty"`
}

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

	Diagnostics []Step    `json:"diagnostics"`
	Remediation []Step    `json:"remediation"`
	Commands    []Command `json:"commands,omitempty"`

	// RelatedMetrics, RelatedLogs and RelatedTraces are queries the console
	// turns into links, so a step that says "inspect the pool" is one click
	// rather than a search somebody has to compose under pressure.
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
	metrics     []string
	logs        []string
	traces      []string
	commands    func(Signals, Target) []Command
}

// minimumConfidence is how much of a pattern must be present before it is
// offered. Half: a playbook that matched one condition out of four is a guess,
// and a wrong playbook costs more time than no playbook.
const minimumConfidence = 0.5

// Match returns the playbooks the evidence supports, best first.
//
// SafeOnly is not a parameter: destructive commands are never emitted. The
// filter is in Commands rather than at the call site so that no future caller
// can opt out of it by forgetting a flag.
func Match(signals Signals, target Target) []Playbook {
	out := make([]Playbook, 0, 4)
	symptom := map[string]bool{}
	for _, r := range registry {
		matched, checked := r.match(signals)
		if checked == 0 || len(matched) == 0 {
			continue
		}
		confidence := float64(len(matched)) / float64(checked)
		if confidence < minimumConfidence {
			continue
		}

		book := Playbook{
			ID: r.id, Title: r.title, Condition: r.condition,
			Confidence:     round2(confidence),
			Matched:        matched,
			Diagnostics:    numbered(r.diagnostics),
			Remediation:    numbered(r.remediation),
			RelatedMetrics: r.metrics,
			RelatedLogs:    r.logs,
			RelatedTraces:  r.traces,
		}
		if r.commands != nil {
			book.Commands = safeOnly(r.commands(signals, target))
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

// safeOnly drops the destructive commands. Nothing else in this package can
// produce one, and this is the guarantee rather than the convention.
func safeOnly(commands []Command) []Command {
	out := make([]Command, 0, len(commands))
	for _, c := range commands {
		if c.Safety == SafetyDestructive {
			continue
		}
		out = append(out, c)
	}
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

// IDs lists every playbook this build knows, for the console's filter and for
// a test that asserts the registry is complete.
func IDs() []string {
	out := make([]string, 0, len(registry))
	for _, r := range registry {
		out = append(out, r.id)
	}
	sort.Strings(out)
	return out
}

// Describe renders a playbook as the paragraph an incident timeline shows.
func Describe(book Playbook) string {
	if len(book.Diagnostics) == 0 {
		return book.Title
	}
	return fmt.Sprintf("%s (%d%% of the pattern matched): start with %s",
		book.Title, int(book.Confidence*100), strings.ToLower(book.Diagnostics[0].Action))
}
