package alerting

import (
	"sort"
	"strconv"
	"strings"

	"github.com/helios-io/helios/internal/model"
)

// Grouping. A deploy that breaks six services is one incident to a human and
// must be one message; six messages thirty seconds apart is how a channel gets
// muted, which costs the seventh alert that mattered.

// Alert pairs a state with the rule that produced it, which is what a
// notification renders and what the API returns. The two are kept separate in
// storage and joined here, because a rule changes and the alerts it already
// produced should still say what they said.
type Alert struct {
	State State
	Rule  Rule
	// Silenced carries the silence that suppressed this alert, when one did.
	Silenced *Silence
	// Runbook is the URL the service registry holds for this service, copied
	// in by the runner. It is on the alert rather than looked up at render
	// time so the message and the API answer from the same fact.
	Runbook string
	// Cause is the RCA narrative as it stood when the alert fired, and
	// CausePhrase the same in catalogue form, for a message in another
	// language.
	Cause       string
	CausePhrase *model.Phrase
	// TopError is the most frequent kind of failure when an error-rate alert
	// fired: the rate says the service is failing, this says how.
	TopError *model.ErrorClass
}

// Group is a set of alerts delivered together.
type Group struct {
	Key    string
	Labels map[string]string
	Alerts []Alert
}

// Group buckets alerts by the labels their rules name.
//
// The default — no group_by — is one group per rule, not one group for
// everything: alerts from unrelated rules in one message read as a list nobody
// finishes.
func GroupAlerts(alerts []Alert) []Group {
	buckets := make(map[string]*Group, len(alerts))
	order := make([]string, 0, len(alerts))

	for _, alert := range alerts {
		labels := groupLabels(alert)
		key := groupKey(labels)
		bucket, ok := buckets[key]
		if !ok {
			bucket = &Group{Key: key, Labels: labels}
			buckets[key] = bucket
			order = append(order, key)
		}
		bucket.Alerts = append(bucket.Alerts, alert)
	}

	groups := make([]Group, 0, len(order))
	for _, key := range order {
		groups = append(groups, *buckets[key])
	}
	return groups
}

func groupLabels(alert Alert) map[string]string {
	by := alert.Rule.Definition.GroupBy
	if len(by) == 0 {
		return map[string]string{"rule": alert.Rule.Name}
	}

	labels := make(map[string]string, len(by))
	for _, label := range by {
		switch strings.ToLower(label) {
		case "service":
			labels["service"] = alert.State.Service
		case "environment", "env":
			labels["environment"] = alert.State.Environment
		case "operation":
			labels["operation"] = alert.State.Operation
		case "severity":
			labels["severity"] = string(alert.Rule.Severity)
		case "rule":
			labels["rule"] = alert.Rule.Name
		}
	}
	if len(labels) == 0 {
		labels["rule"] = alert.Rule.Name
	}
	return labels
}

// groupKey is order-independent, so a rule that lists its labels in a different
// order does not produce a second group holding the same alerts.
func groupKey(labels map[string]string) string {
	keys := make([]string, 0, len(labels))
	for key := range labels {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	var b strings.Builder
	for i, key := range keys {
		if i > 0 {
			b.WriteByte('\x00')
		}
		b.WriteString(key)
		b.WriteByte('=')
		b.WriteString(labels[key])
	}
	return b.String()
}

// Title is the one line a group leads with.
func (g Group) Title() string {
	if len(g.Alerts) == 1 {
		alert := g.Alerts[0]
		return alert.Rule.Name + " · " + alert.State.Service
	}
	services := make([]string, 0, len(g.Alerts))
	seen := make(map[string]struct{}, len(g.Alerts))
	for _, alert := range g.Alerts {
		if _, ok := seen[alert.State.Service]; ok {
			continue
		}
		seen[alert.State.Service] = struct{}{}
		services = append(services, alert.State.Service)
	}
	sort.Strings(services)
	return plural(len(g.Alerts), "alert") + " · " + strings.Join(services, ", ")
}

// Severity of a group is its worst member: a group containing one critical is
// critical, however many warnings sit beside it.
func (g Group) Severity() Severity {
	worst := SeverityInfo
	for _, alert := range g.Alerts {
		if severityRank(alert.Rule.Severity) > severityRank(worst) {
			worst = alert.Rule.Severity
		}
	}
	return worst
}

func severityRank(s Severity) int {
	switch s {
	case SeverityCritical:
		return 3
	case SeverityWarning:
		return 2
	case SeverityInfo:
		return 1
	default:
		return 0
	}
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return strconv.Itoa(n) + " " + noun + "s"
}
