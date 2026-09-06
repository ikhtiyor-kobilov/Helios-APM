package incident

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// The postmortem is generated rather than authored from scratch.
//
// Markdown, because a postmortem is pasted into whatever the team already uses
// — a wiki, a pull request, a chat thread — and because a document that needs
// HELIOS running to be read is a document nobody keeps. Everything HELIOS knows
// is filled in; the three things only a human knows have headings waiting.

// Postmortem renders the incident, its frozen analysis and its timeline.
//
// now is only used for an incident that has not resolved: the duration of a
// resolved one comes from its own stamps, so re-exporting last month's
// postmortem produces the same document it did last month.
func Postmortem(i Incident, events []Event, now time.Time) string {
	var b strings.Builder

	fmt.Fprintf(&b, "# %s\n\n", strings.TrimSpace(i.Title))
	if i.Summary != "" {
		fmt.Fprintf(&b, "%s\n\n", i.Summary)
	}

	duration := humanDuration(i.Duration(now))
	if i.ResolvedAt == nil {
		duration += " (ongoing)"
	}
	owner := i.AssigneeName
	if strings.TrimSpace(owner) == "" {
		owner = "_unassigned_"
	}

	// A table rather than prose: these are the six facts every reader checks
	// before deciding whether to read the rest.
	b.WriteString("| | |\n| --- | --- |\n")
	fmt.Fprintf(&b, "| **Status** | %s |\n", i.Status)
	fmt.Fprintf(&b, "| **Severity** | %s |\n", i.Severity)
	fmt.Fprintf(&b, "| **Service** | %s |\n", serviceLabel(i))
	fmt.Fprintf(&b, "| **Started** | %s |\n", i.StartedAt.UTC().Format(time.RFC3339))
	fmt.Fprintf(&b, "| **Duration** | %s |\n", duration)
	fmt.Fprintf(&b, "| **Owner** | %s |\n\n", owner)

	section(&b, "Impact", i.Impact)
	section(&b, "Root cause", i.RootCause)
	writeAnalysis(&b, i.RCASnapshot)
	writeTimeline(&b, events)
	section(&b, "Lessons and follow-ups", i.Lessons)

	return b.String()
}

func serviceLabel(i Incident) string {
	if i.Service == "" {
		return "_not attributed_"
	}
	if i.Environment == "" {
		return i.Service
	}
	return i.Service + " (" + i.Environment + ")"
}

// section writes a heading with the operator's text, or marks it as still
// waiting. A blank heading reads as "there was no root cause", which is never
// what it means.
func section(b *strings.Builder, heading, body string) {
	fmt.Fprintf(b, "## %s\n\n", heading)
	if strings.TrimSpace(body) == "" {
		b.WriteString("_Not written yet._\n\n")
		return
	}
	fmt.Fprintf(b, "%s\n\n", strings.TrimSpace(body))
}

// writeAnalysis renders the snapshot taken when the incident was detected.
//
// A snapshot this build cannot parse is skipped rather than fatal: it was
// written by whatever version was running at the time, and the rest of the
// document is still worth having.
func writeAnalysis(b *strings.Builder, raw json.RawMessage) {
	if len(raw) == 0 {
		return
	}
	var result model.RCAResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return
	}
	if result.Narrative == "" && len(result.Causes) == 0 && len(result.Notes) == 0 {
		return
	}

	b.WriteString("## What the analysis said at detection\n\n")
	if result.Narrative != "" {
		fmt.Fprintf(b, "%s\n\n", result.Narrative)
	}
	for _, cause := range result.Causes {
		// The score beside the sentence: a narrative without the evidence
		// under it is an assertion, and the ranking is the evidence.
		fmt.Fprintf(b, "- **%s** — score %.2f", cause.Subject(), cause.Score)
		if cause.Summary != "" {
			fmt.Fprintf(b, ": %s", cause.Summary)
		}
		b.WriteString("\n")
	}
	if len(result.Causes) > 0 {
		b.WriteString("\n")
	}
	for _, note := range result.Notes {
		fmt.Fprintf(b, "> %s\n", note)
	}
	if len(result.Notes) > 0 {
		b.WriteString("\n")
	}
}

func writeTimeline(b *strings.Builder, events []Event) {
	if len(events) == 0 {
		return
	}
	ordered := slices.Clone(events)
	// Sorted here rather than trusted from the caller: the export is read by
	// people, and a timeline out of order is worse than no timeline.
	slices.SortStableFunc(ordered, func(a, c Event) int { return a.OccurredAt.Compare(c.OccurredAt) })

	b.WriteString("## Timeline\n\n")
	for _, event := range ordered {
		fmt.Fprintf(b, "- **%s** — %s: %s\n",
			event.OccurredAt.UTC().Format("15:04:05 UTC"), event.Actor, strings.TrimSpace(event.Text))
	}
	b.WriteString("\n")
}

// humanDuration is the same ladder slo.humanWindow uses, kept short: a
// postmortem header wants "42m", not "42m13.482s".
func humanDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	switch {
	case d >= 24*time.Hour:
		return fmt.Sprintf("%dd%dh", int(d.Hours())/24, int(d.Hours())%24)
	case d >= time.Hour:
		return fmt.Sprintf("%dh%dm", int(d.Hours()), int(d.Minutes())%60)
	case d >= time.Minute:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	default:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
}
