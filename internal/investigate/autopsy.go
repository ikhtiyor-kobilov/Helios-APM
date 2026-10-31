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

	// The engine's sentences in catalogue form, for the console to say in the
	// reader's language; nil beside what a person wrote, which is shown as it
	// was written. WhatHappenedPhrases are its sentences one by one. The
	// Markdown stays English: it is the copy that leaves the product.
	WhatHappenedPhrases []model.Phrase `json:"what_happened_phrases,omitempty"`
	RootCausePhrase     *model.Phrase  `json:"root_cause_phrase,omitempty"`
	FirstBadEventPhrase *model.Phrase  `json:"first_bad_event_phrase,omitempty"`

	Timeline          []AutopsyEntry    `json:"timeline"`
	AffectedServices  []string          `json:"affected_services"`
	AffectedEndpoints []string          `json:"affected_endpoints"`
	BlastRadius       model.BlastRadius `json:"blast_radius"`
	CausalChain       []string          `json:"causal_chain"`
	Deployment        string            `json:"deployment_relation,omitempty"`
	Evidence          []model.Evidence  `json:"evidence"`

	// DetectionSeconds is how long it took to notice, and RecoverySeconds how
	// long it took to end. They are separate because they are fixed by
	// different things: the first by monitoring, the second by resilience.
	DetectionSeconds float64 `json:"detection_seconds,omitempty"`
	RecoverySeconds  float64 `json:"recovery_seconds,omitempty"`

	Prevention        []string `json:"recommended_prevention"`
	MissingAlerts     []string `json:"missing_alerts"`
	MissingSLOs       []string `json:"missing_slos"`
	MissingResilience []string `json:"missing_resilience"`

	// The lists' phrases, index for index. A prevention step is the
	// playbook's own text, which the console already says from the
	// playbook's catalogue: its phrase is null and PreventionPlaybook names
	// the playbook it came from.
	PreventionPlaybook       string          `json:"prevention_playbook,omitempty"`
	PreventionPhrases        []*model.Phrase `json:"prevention_phrases"`
	MissingAlertsPhrases     []*model.Phrase `json:"missing_alerts_phrases"`
	MissingSLOsPhrases       []*model.Phrase `json:"missing_slos_phrases"`
	MissingResiliencePhrases []*model.Phrase `json:"missing_resilience_phrases"`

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
	}

	report.WhatHappened, report.WhatHappenedPhrases = whatHappened(in)
	report.RootCause, report.RootCausePhrase = rootCauseSentence(in)
	report.FirstBadEvent, report.FirstBadEventPhrase = firstBadSentence(inv)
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

	if len(inv.Playbooks) > 0 {
		report.PreventionPlaybook = inv.Playbooks[0].ID
	}
	report.Prevention, report.PreventionPhrases = split(prevention(inv))
	report.MissingAlerts, report.MissingAlertsPhrases = split(missingAlerts(in))
	report.MissingSLOs, report.MissingSLOsPhrases = split(missingSLOs(in))
	report.MissingResilience, report.MissingResiliencePhrases = split(missingResilience(inv))
	report.Markdown = render(report, in)
	return report
}

// line is one sentence of a list and its phrase, kept together so that
// removing a duplicate removes both.
type line struct {
	text   string
	phrase *model.Phrase
}

func split(lines []line) ([]string, []*model.Phrase) {
	texts := make([]string, len(lines))
	phrases := make([]*model.Phrase, len(lines))
	for i, l := range lines {
		texts[i], phrases[i] = l.text, l.phrase
	}
	return texts, phrases
}

func whatHappened(in AutopsyInput) (string, []model.Phrase) {
	if strings.TrimSpace(in.Impact) != "" {
		// A person's account of the impact beats a count of endpoints.
		return strings.TrimSpace(in.Impact), nil
	}
	inv := in.Investigation
	if inv.Explanation.Summary != "" && len(inv.Explanation.Reasons) > 0 {
		var phrases []model.Phrase
		if len(inv.Explanation.ReasonPhrases) == len(inv.Explanation.Reasons) {
			phrases = inv.Explanation.ReasonPhrases
		}
		return strings.Join(inv.Explanation.Reasons, " "), phrases
	}
	if inv.Blast.SummaryPhrase != nil {
		return inv.Blast.Summary, []model.Phrase{*inv.Blast.SummaryPhrase}
	}
	return inv.Blast.Summary, nil
}

func rootCauseSentence(in AutopsyInput) (string, *model.Phrase) {
	if strings.TrimSpace(in.RootCause) != "" {
		return strings.TrimSpace(in.RootCause), nil
	}
	if in.Investigation.RootCause == nil {
		return "No root cause was established: the window held no confirmed failure to attribute.",
			model.Say("say.autopsy.noRootCause")
	}
	return in.Investigation.RootCause.Summary, in.Investigation.RootCause.SummaryPhrase
}

func firstBadSentence(inv Investigation) (string, *model.Phrase) {
	if inv.FirstBad == nil {
		return "No first bad event was identified.", model.Say("say.autopsy.noFirstBad")
	}
	// A reason without a phrase is passed as its English, which the console
	// shows as it is rather than not at all.
	var reason any = inv.FirstBad.Reason
	if inv.FirstBad.ReasonPhrase != nil {
		reason = inv.FirstBad.ReasonPhrase
	}
	return fmt.Sprintf("%s — %s",
			inv.FirstBad.Event.Timestamp.UTC().Format(time.RFC3339), inv.FirstBad.Reason),
		model.Say("say.autopsy.firstBad", "at", inv.FirstBad.Event.Timestamp, "reason", reason)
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
func prevention(inv Investigation) []line {
	out := make([]line, 0, 6)
	// Only the best-matching playbook's remediation. The second one's advice
	// is for a problem that mostly did not happen.
	if len(inv.Playbooks) > 0 {
		for _, step := range inv.Playbooks[0].Remediation {
			out = append(out, line{text: step.Action})
		}
	}
	if len(out) == 0 {
		out = append(out, line{"No playbook matched this incident's evidence; the prevention is a judgement call.",
			model.Say("say.autopsy.noPlaybook")})
	}
	return out
}

// missingAlerts names the services in the causal chain that nothing was
// watching.
func missingAlerts(in AutopsyInput) []line {
	if !in.KnownCoverage {
		return []line{{"alert coverage was not checked for this report", model.Say("say.autopsy.alerts.unchecked")}}
	}
	covered := setOf(in.AlertedServices)
	var out []line
	for _, component := range in.Investigation.Graph.ChainLabels {
		if !covered[component] {
			out = append(out, line{fmt.Sprintf("no alert rule covers %s, which is in the causal chain", component),
				model.Say("say.autopsy.alerts.chain", "component", component)})
		}
	}
	// The first bad event's component matters most: an alert there is the one
	// that would have caught this before it spread.
	if in.Investigation.FirstBad != nil {
		if component := in.Investigation.FirstBad.Event.Component(); !covered[component] {
			out = append([]line{{fmt.Sprintf("no alert rule covers %s, where the incident started", component),
				model.Say("say.autopsy.alerts.start", "component", component)}}, out...)
		}
	}
	if len(out) == 0 {
		out = append(out, line{"every component in the causal chain already has an alert rule",
			model.Say("say.autopsy.alerts.covered")})
	}
	return dedupe(out)
}

func missingSLOs(in AutopsyInput) []line {
	if !in.KnownCoverage {
		return []line{{"SLO coverage was not checked for this report", model.Say("say.autopsy.slos.unchecked")}}
	}
	covered := setOf(in.SLOServices)
	var out []line
	for _, service := range in.Investigation.Blast.Services {
		if !covered[service] {
			out = append(out, line{fmt.Sprintf("%s has no objective, so this outage consumed no error budget", service),
				model.Say("say.autopsy.slos.missing", "service", service)})
		}
	}
	if len(out) == 0 {
		out = append(out, line{"every affected service already has an objective", model.Say("say.autopsy.slos.covered")})
	}
	return dedupe(out)
}

// missingResilience maps the matched playbook onto the mechanism that would
// have contained the failure.
//
// It is a fixed table rather than a judgement: the mechanism that contains a
// retry storm is backoff and a circuit breaker, every time, and an incident
// review that has to rediscover that is a review that will not.
var resilienceByPlaybook = map[string][]line{
	playbook.DBPoolExhaustion: {
		{"a statement timeout, so one query cannot hold a connection indefinitely",
			model.Say("say.resilience.statementTimeout")},
		{"a pool-utilisation alert below saturation rather than at it", model.Say("say.resilience.poolAlert")},
	},
	playbook.DependencyTimeout: {
		{"a circuit breaker on the failing dependency, so failures fail fast", model.Say("say.resilience.circuitBreaker")},
		{"a timeout set from the dependency's observed p99 rather than a round number",
			model.Say("say.resilience.timeoutFromP99")},
	},
	playbook.RetryStorm: {
		{"exponential backoff with jitter on every retrying client", model.Say("say.resilience.backoff")},
		{"a retry budget, so three layers cannot multiply into twenty-seven attempts",
			model.Say("say.resilience.retryBudget")},
	},
	playbook.CacheLatency: {
		{"a cache-optional path, so a cache outage degrades instead of failing", model.Say("say.resilience.cacheOptional")},
	},
	playbook.QueueLag: {
		{"a consumer-lag alert with a threshold below the point processing stops keeping up",
			model.Say("say.resilience.lagAlert")},
	},
	playbook.ConnectionRefused: {
		{"a health check that removes an unhealthy instance before traffic reaches it",
			model.Say("say.resilience.healthCheck")},
	},
	playbook.SlowQuery: {
		{"a statement timeout, and an alert on query latency rather than on service latency",
			model.Say("say.resilience.queryLatencyAlert")},
	},
	playbook.MemoryPressure: {{"a memory limit with an alert below it, rather than a restart loop",
		model.Say("say.resilience.memoryLimit")}},
	playbook.CPUSaturation: {{"autoscaling on the saturating signal, or a capacity review",
		model.Say("say.resilience.autoscaling")}},
	playbook.CPUThrottling: {{"a runtime sized to its CPU quota, and an alert on throttled periods",
		model.Say("say.resilience.cpuQuota")}},
	playbook.DiskPressure: {{"a disk alert at 80%, which is where there is still time to act",
		model.Say("say.resilience.diskAlert")}},
	playbook.HTTP5xxSpike: {{"an error-rate alert on the endpoint rather than on the service",
		model.Say("say.resilience.endpointErrorAlert")}},
	playbook.HighP99Latency: {{"a latency objective on the affected endpoint",
		model.Say("say.resilience.latencyObjective")}},
}

func missingResilience(inv Investigation) []line {
	var out []line
	for _, book := range inv.Playbooks {
		out = append(out, resilienceByPlaybook[book.ID]...)
	}
	if len(out) == 0 {
		out = append(out, line{"no mechanism is recommended: no playbook matched this incident's evidence",
			model.Say("say.autopsy.noResilience")})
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

func dedupe(lines []line) []line {
	seen := make(map[string]bool, len(lines))
	out := make([]line, 0, len(lines))
	for _, l := range lines {
		if seen[l.text] {
			continue
		}
		seen[l.text] = true
		out = append(out, l)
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
