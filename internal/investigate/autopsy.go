package investigate

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/playbook"
)

// The autopsy: the postmortem's factual half, written by the system.
//
// Phase 15 gave an incident three free-text fields for a human to fill in —
// impact, root cause, lessons — and they are still the important ones. This
// fills in everything around them that nobody should be retyping at midnight:
// what happened, when it started, what it reached, how it spread, how long it
// took to recover, and which of the three things that would have caught it
// earlier are missing.
//
// The last part is the one that changes anything. An incident review that ends
// at "we fixed it" produces the same incident again; one that ends at "there
// was no alert on this dependency's latency, and no SLO on this endpoint"
// produces two tickets.

// AutopsyInput is the incident's own facts, which the engine does not read.
//
// They are passed in rather than fetched so the autopsy is a pure function:
// the same investigation and the same incident always produce the same
// document, which is what makes it quotable in a review.
type AutopsyInput struct {
	Investigation Investigation
	Title         string
	Status        string
	StartedAt     time.Time
	DetectedAt    time.Time
	ResolvedAt    *time.Time
	// Impact, RootCause and Lessons are what a human wrote. They lead the
	// document where they exist: a person's account of the impact beats a
	// count of affected endpoints.
	Impact    string
	RootCause string
	Lessons   string
	// AlertedServices is which services already have an alert rule, and
	// SLOServices which already have an objective. Without them the autopsy
	// cannot tell "no alert exists" from "we did not look", so it says the
	// latter.
	AlertedServices []string
	SLOServices     []string
	KnownCoverage   bool
}

// AutopsyEntry is one line of the chronology.
type AutopsyEntry struct {
	At   time.Time `json:"at"`
	What string    `json:"what"`
	// Source links the line back to what it came from, so a reader can open
	// the trace, the log or the metric behind it.
	Source  string `json:"source,omitempty"`
	EventID string `json:"event_id,omitempty"`
	Kind    string `json:"kind,omitempty"`
}

// Autopsy is the generated report.
type Autopsy struct {
	IncidentID  int64     `json:"incident_id"`
	Title       string    `json:"title"`
	GeneratedAt time.Time `json:"generated_at"`

	WhatHappened  string `json:"what_happened"`
	RootCause     string `json:"root_cause"`
	FirstBadEvent string `json:"first_bad_event"`

	Timeline          []AutopsyEntry          `json:"timeline"`
	AffectedServices  []string                `json:"affected_services"`
	AffectedEndpoints []string                `json:"affected_endpoints"`
	BlastRadius       model.BlastRadius       `json:"blast_radius"`
	CausalChain       []string                `json:"causal_chain"`
	Deployment        string                  `json:"deployment_relation,omitempty"`
	Evidence          []model.Evidence        `json:"evidence"`
	Similar           []model.SimilarIncident `json:"similar_incidents,omitempty"`

	// DetectionSeconds is how long it took to notice, and RecoverySeconds how
	// long it took to end. They are separate because they are fixed by
	// different things: the first by monitoring, the second by resilience.
	DetectionSeconds float64 `json:"detection_seconds,omitempty"`
	RecoverySeconds  float64 `json:"recovery_seconds,omitempty"`

	Prevention        []string `json:"recommended_prevention"`
	MissingAlerts     []string `json:"missing_alerts"`
	MissingSLOs       []string `json:"missing_slos"`
	MissingResilience []string `json:"missing_resilience"`

	// Markdown is the whole thing as a document, because a postmortem is
	// pasted into a wiki and nobody pastes JSON.
	Markdown string `json:"markdown"`
}

// GenerateAutopsy writes the report.
func GenerateAutopsy(in AutopsyInput) Autopsy {
	inv := in.Investigation

	report := Autopsy{
		IncidentID:        inv.IncidentID,
		Title:             in.Title,
		GeneratedAt:       inv.ComputedAt,
		AffectedServices:  inv.Blast.Services,
		AffectedEndpoints: inv.Blast.Endpoints,
		BlastRadius:       inv.Blast,
		CausalChain:       inv.Graph.ChainLabels,
		Similar:           inv.Similar,
	}

	report.WhatHappened = whatHappened(in)
	report.RootCause = rootCauseSentence(in)
	report.FirstBadEvent = firstBadSentence(inv)
	report.Timeline = chronology(inv)
	report.Deployment = deploymentSentence(inv)
	if inv.RootCause != nil {
		report.Evidence = inv.RootCause.Evidence
	}

	if !in.DetectedAt.IsZero() && !in.StartedAt.IsZero() {
		report.DetectionSeconds = in.DetectedAt.Sub(in.StartedAt).Seconds()
	}
	if in.ResolvedAt != nil && !in.StartedAt.IsZero() {
		report.RecoverySeconds = in.ResolvedAt.Sub(in.StartedAt).Seconds()
	}

	report.Prevention = prevention(inv)
	report.MissingAlerts = missingAlerts(in)
	report.MissingSLOs = missingSLOs(in)
	report.MissingResilience = missingResilience(inv)
	report.Markdown = render(report, in)
	return report
}

func whatHappened(in AutopsyInput) string {
	if strings.TrimSpace(in.Impact) != "" {
		// A person's account of the impact beats a count of endpoints.
		return strings.TrimSpace(in.Impact)
	}
	inv := in.Investigation
	if inv.Explanation.Summary != "" && len(inv.Explanation.Reasons) > 0 {
		return strings.Join(inv.Explanation.Reasons, " ")
	}
	return inv.Blast.Summary
}

func rootCauseSentence(in AutopsyInput) string {
	if strings.TrimSpace(in.RootCause) != "" {
		return strings.TrimSpace(in.RootCause)
	}
	if in.Investigation.RootCause == nil {
		return "No root cause was established: the window held no confirmed failure to attribute."
	}
	return in.Investigation.RootCause.Summary
}

func firstBadSentence(inv Investigation) string {
	if inv.FirstBad == nil {
		return "No first bad event was identified."
	}
	return fmt.Sprintf("%s — %s",
		inv.FirstBad.Event.Timestamp.UTC().Format(time.RFC3339), inv.FirstBad.Reason)
}

// chronology is the timeline reduced to the lines worth reading.
//
// Every failing span is on the investigation's timeline and almost none of
// them belong in a postmortem: one line per distinct thing that happened, in
// order, is what a reader can follow.
func chronology(inv Investigation) []AutopsyEntry {
	entries := make([]AutopsyEntry, 0, 16)
	seen := map[string]bool{}

	for _, event := range inv.Timeline {
		// One line per component and type: forty timeouts on one service are
		// one fact.
		key := event.Component() + "\x00" + string(event.Type)
		if seen[key] {
			continue
		}
		seen[key] = true

		what := event.Message
		if what == "" {
			what = fmt.Sprintf("%s on %s", event.Type, event.Subject())
		}
		if event.FirstBad {
			what = "first bad event: " + what
		}
		entries = append(entries, AutopsyEntry{
			At: event.Timestamp, What: what, Kind: string(event.Type),
			EventID: event.ID, Source: event.Subject(),
		})
	}

	for _, anomaly := range inv.Anomalies {
		key := "anomaly\x00" + anomaly.Subject + anomaly.Metric
		if seen[key] {
			continue
		}
		seen[key] = true
		entries = append(entries, AutopsyEntry{
			At: anomaly.Timestamp, What: anomaly.Summary,
			Kind: string(anomaly.Kind), Source: anomaly.Subject,
		})
	}

	sort.SliceStable(entries, func(i, j int) bool { return entries[i].At.Before(entries[j].At) })
	return entries
}

func deploymentSentence(inv Investigation) string {
	if inv.RootCause != nil && inv.RootCause.Change != nil {
		change := inv.RootCause.Change
		return fmt.Sprintf("%s was deployed at %s, %s before the root component first moved",
			change.Label(), change.OccurredAt.UTC().Format(time.RFC3339),
			relativeTo(change.OccurredAt, inv.RootCause.FirstSeen))
	}
	if len(inv.Deployments) == 0 {
		return ""
	}
	return fmt.Sprintf("%d changes were logged near this window, none of them close enough to the root component to be implicated",
		len(inv.Deployments))
}

func relativeTo(from, to time.Time) string {
	d := to.Sub(from)
	if d < 0 {
		d = -d
	}
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%.0f seconds", d.Seconds())
	default:
		return fmt.Sprintf("%.0f minutes", d.Minutes())
	}
}

// prevention is the playbook's remediation, promoted into the report. It is
// the same advice the incident page gave while it was happening, which is the
// point: a review should not discover a different answer from the one the
// system offered.
func prevention(inv Investigation) []string {
	out := make([]string, 0, 6)
	for _, book := range inv.Playbooks {
		for _, step := range book.Remediation {
			out = append(out, step.Action)
		}
		// Only the best-matching playbook's remediation. The second one's
		// advice is for a problem that mostly did not happen.
		break
	}
	if len(out) == 0 {
		out = append(out, "No playbook matched this incident's evidence; the prevention is a judgement call.")
	}
	return out
}

// missingAlerts names the services in the causal chain that nothing was
// watching.
func missingAlerts(in AutopsyInput) []string {
	if !in.KnownCoverage {
		return []string{"alert coverage was not checked for this report"}
	}
	covered := setOf(in.AlertedServices)
	var out []string
	for _, component := range in.Investigation.Graph.ChainLabels {
		if !covered[component] {
			out = append(out, fmt.Sprintf("no alert rule covers %s, which is in the causal chain", component))
		}
	}
	// The first bad event's component matters most: an alert there is the one
	// that would have caught this before it spread.
	if in.Investigation.FirstBad != nil {
		if component := in.Investigation.FirstBad.Event.Component(); !covered[component] {
			out = append([]string{fmt.Sprintf(
				"no alert rule covers %s, where the incident started", component)}, out...)
		}
	}
	if len(out) == 0 {
		out = append(out, "every component in the causal chain already has an alert rule")
	}
	return dedupe(out)
}

func missingSLOs(in AutopsyInput) []string {
	if !in.KnownCoverage {
		return []string{"SLO coverage was not checked for this report"}
	}
	covered := setOf(in.SLOServices)
	var out []string
	for _, service := range in.Investigation.Blast.Services {
		if !covered[service] {
			out = append(out, fmt.Sprintf("%s has no objective, so this outage consumed no error budget", service))
		}
	}
	if len(out) == 0 {
		out = append(out, "every affected service already has an objective")
	}
	return dedupe(out)
}

// missingResilience maps the matched playbook onto the mechanism that would
// have contained the failure.
//
// It is a fixed table rather than a judgement: the mechanism that contains a
// retry storm is backoff and a circuit breaker, every time, and an incident
// review that has to rediscover that is a review that will not.
var resilienceByPlaybook = map[string][]string{
	playbook.DBPoolExhaustion: {
		"a statement timeout, so one query cannot hold a connection indefinitely",
		"a pool-utilisation alert below saturation rather than at it",
	},
	playbook.DependencyTimeout: {
		"a circuit breaker on the failing dependency, so failures fail fast",
		"a timeout set from the dependency's observed p99 rather than a round number",
	},
	playbook.RetryStorm: {
		"exponential backoff with jitter on every retrying client",
		"a retry budget, so three layers cannot multiply into twenty-seven attempts",
	},
	playbook.CacheLatency: {
		"a cache-optional path, so a cache outage degrades instead of failing",
	},
	playbook.QueueLag: {
		"a consumer-lag alert with a threshold below the point processing stops keeping up",
	},
	playbook.ConnectionRefused: {
		"a health check that removes an unhealthy instance before traffic reaches it",
	},
	playbook.SlowQuery: {
		"a statement timeout, and an alert on query latency rather than on service latency",
	},
	playbook.MemoryPressure: {"a memory limit with an alert below it, rather than a restart loop"},
	playbook.CPUSaturation:  {"autoscaling on the saturating signal, or a capacity review"},
	playbook.CPUThrottling:  {"a runtime sized to its CPU quota, and an alert on throttled periods"},
	playbook.DiskPressure:   {"a disk alert at 80%, which is where there is still time to act"},
	playbook.HTTP5xxSpike:   {"an error-rate alert on the endpoint rather than on the service"},
	playbook.HighP99Latency: {"a latency objective on the affected endpoint"},
}

func missingResilience(inv Investigation) []string {
	var out []string
	for _, book := range inv.Playbooks {
		out = append(out, resilienceByPlaybook[book.ID]...)
	}
	if len(out) == 0 {
		out = append(out, "no mechanism is recommended: no playbook matched this incident's evidence")
	}
	return dedupe(out)
}

func setOf(values []string) map[string]bool {
	out := make(map[string]bool, len(values))
	for _, v := range values {
		out[v] = true
	}
	return out
}

func dedupe(values []string) []string {
	seen := make(map[string]bool, len(values))
	out := values[:0]
	for _, v := range values {
		if seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

// render writes the whole report as Markdown, because a postmortem is pasted
// into a wiki and nobody pastes JSON.
func render(report Autopsy, in AutopsyInput) string {
	var b strings.Builder

	title := report.Title
	if title == "" {
		title = fmt.Sprintf("Incident %d", report.IncidentID)
	}
	fmt.Fprintf(&b, "# Incident autopsy — %s\n\n", title)
	fmt.Fprintf(&b, "Generated %s by HELIOS %s. Every number below is computed from telemetry and can be recomputed from the evidence beside it.\n\n",
		report.GeneratedAt.UTC().Format(time.RFC3339), in.Investigation.Engine)

	section(&b, "1. What happened", report.WhatHappened)
	section(&b, "2. Root cause", report.RootCause)
	section(&b, "3. First bad event", report.FirstBadEvent)

	b.WriteString("## 4. Timeline\n\n")
	for _, entry := range report.Timeline {
		fmt.Fprintf(&b, "- **%s** — %s\n", entry.At.UTC().Format("15:04:05"), entry.What)
	}
	b.WriteString("\n")

	list(&b, "5. Affected services", report.AffectedServices)
	list(&b, "6. Affected endpoints", report.AffectedEndpoints)
	section(&b, "7. Blast radius", report.BlastRadius.Summary)

	if len(report.CausalChain) > 0 {
		section(&b, "8. Causal chain", strings.Join(report.CausalChain, " → "))
	}
	if report.Deployment != "" {
		section(&b, "9. Deployment relation", report.Deployment)
	}

	b.WriteString("## 10. Evidence\n\n")
	for _, evidence := range report.Evidence {
		mark := "✓"
		if evidence.Relation == model.RelationContradicts {
			mark = "✗"
		}
		fmt.Fprintf(&b, "- %s %s\n", mark, evidence.Summary)
	}
	b.WriteString("\n")

	if report.RecoverySeconds > 0 {
		section(&b, "11. Recovery time",
			fmt.Sprintf("%s from the first bad event to resolution, of which %s was before anybody knew.",
				duration(report.RecoverySeconds), duration(report.DetectionSeconds)))
	}

	list(&b, "12. Recommended prevention", report.Prevention)
	list(&b, "13. Missing alerts", report.MissingAlerts)
	list(&b, "14. Missing SLOs", report.MissingSLOs)
	list(&b, "15. Missing resilience", report.MissingResilience)

	if len(report.Similar) > 0 {
		b.WriteString("## Similar past incidents\n\n")
		for _, similar := range report.Similar {
			fmt.Fprintf(&b, "- **#%d %s** (%.0f/100 similar): %s\n",
				similar.IncidentID, similar.Title, similar.Similarity, similar.RootCause)
		}
		b.WriteString("\n")
	}

	if strings.TrimSpace(in.Lessons) != "" {
		section(&b, "Lessons", strings.TrimSpace(in.Lessons))
	}
	return b.String()
}

func section(b *strings.Builder, heading, body string) {
	if strings.TrimSpace(body) == "" {
		return
	}
	fmt.Fprintf(b, "## %s\n\n%s\n\n", heading, body)
}

func list(b *strings.Builder, heading string, items []string) {
	fmt.Fprintf(b, "## %s\n\n", heading)
	if len(items) == 0 {
		b.WriteString("_none_\n\n")
		return
	}
	for _, item := range items {
		fmt.Fprintf(b, "- %s\n", item)
	}
	b.WriteString("\n")
}

func duration(seconds float64) string {
	d := time.Duration(seconds) * time.Second
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%.0f seconds", d.Seconds())
	case d < time.Hour:
		return fmt.Sprintf("%.0f minutes", d.Minutes())
	default:
		return fmt.Sprintf("%.1f hours", d.Hours())
	}
}
