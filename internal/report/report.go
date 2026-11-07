// Package report writes the week down: what got worse, what broke, what is
// still broken.
//
// Nobody opens a dashboard to find out how last week went. A short message on
// Monday morning — the services that got worse and by how much, the incidents
// and how long they took to fix, the checks that are failing right now — is
// read by the people who never open the console at all, which is most of the
// people a platform team answers to.
package report

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/helios-io/helios/internal/i18n"
	"github.com/helios-io/helios/internal/incident"
	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/notify"
)

// Sources are what a report reads. Each is optional: a report without the
// control plane still has the services section.
type Sources struct {
	Services  func(ctx context.Context, f model.ServiceFilter) ([]model.ServiceSummary, error)
	Incidents func(ctx context.Context, f incident.Filter) ([]incident.Incident, error)
}

// Report is one week.
type Report struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`

	Services  int             `json:"services"`
	Calls     uint64          `json:"calls"`
	Worse     []ServiceChange `json:"worse"`
	Incidents IncidentSummary `json:"incidents"`
}

// ServiceChange is one service's week against the week before.
type ServiceChange struct {
	Service      string  `json:"service"`
	ErrorRate    float64 `json:"error_rate"`
	ErrorRateWas float64 `json:"error_rate_was"`
	P95Ms        float64 `json:"p95_ms"`
	P95WasMs     float64 `json:"p95_was_ms"`
	Calls        uint64  `json:"calls"`
	// Why is the change in words, both numbers in it.
	Why string `json:"why"`
}

// IncidentSummary is the week's incidents.
type IncidentSummary struct {
	Opened    int `json:"opened"`
	Resolved  int `json:"resolved"`
	StillOpen int `json:"still_open"`
	// MTTR is the mean time to resolve, over the incidents resolved this
	// week, in minutes. Zero when none were.
	MTTRMinutes float64        `json:"mttr_minutes"`
	Worst       []IncidentLine `json:"worst"`
}

// IncidentLine is one incident as the report lists it.
type IncidentLine struct {
	ID       int64  `json:"id"`
	Title    string `json:"title"`
	Severity string `json:"severity"`
	Service  string `json:"service,omitempty"`
	Minutes  int    `json:"minutes"`
	Open     bool   `json:"open"`
}

// The bar for "worse": at least half a point more failures and half again as
// many, or a p95 30% and 50ms slower, on a service with enough calls to mean it.
const (
	minCalls        = 100
	errorDelta      = 0.005
	errorRatio      = 1.5
	latencyRatio    = 1.3
	latencyDeltaMs  = 50
	maxListed       = 5
	incidentHorizon = 500
)

// Build reads the week ending at end.
func Build(ctx context.Context, src Sources, end time.Time) (Report, error) {
	end = end.UTC()
	week := model.TimeRange{From: end.Add(-7 * 24 * time.Hour), To: end}
	before := model.TimeRange{From: week.From.Add(-7 * 24 * time.Hour), To: week.From}
	r := Report{From: week.From, To: week.To, Worse: []ServiceChange{}}

	if src.Services != nil {
		now, err := src.Services(ctx, model.ServiceFilter{Range: week})
		if err != nil {
			return r, fmt.Errorf("read this week's services: %w", err)
		}
		was, err := src.Services(ctx, model.ServiceFilter{Range: before})
		if err != nil {
			return r, fmt.Errorf("read last week's services: %w", err)
		}
		r.Services = len(now)
		previous := make(map[string]model.RED, len(was))
		for _, s := range was {
			previous[s.Name] = s.RED
		}
		for _, s := range now {
			r.Calls += s.Calls
			if old, ok := previous[s.Name]; ok {
				if change, worse := compare(s.Name, old, s.RED); worse {
					r.Worse = append(r.Worse, change)
				}
			}
		}
		sort.Slice(r.Worse, func(i, j int) bool {
			return r.Worse[i].ErrorRate-r.Worse[i].ErrorRateWas > r.Worse[j].ErrorRate-r.Worse[j].ErrorRateWas
		})
		if len(r.Worse) > maxListed {
			r.Worse = r.Worse[:maxListed]
		}
	}

	if src.Incidents != nil {
		all, err := src.Incidents(ctx, incident.Filter{Limit: incidentHorizon})
		if err != nil {
			return r, fmt.Errorf("read incidents: %w", err)
		}
		r.Incidents = summarise(all, week, end)
	}

	return r, nil
}

func compare(name string, was, now model.RED) (ServiceChange, bool) {
	c := ServiceChange{
		Service: name, Calls: now.Calls,
		ErrorRate: now.ErrorRate, ErrorRateWas: was.ErrorRate,
		P95Ms: float64(now.Latency.P95) / 1e6, P95WasMs: float64(was.Latency.P95) / 1e6,
	}
	if now.Calls < minCalls || was.Calls < minCalls {
		return c, false
	}
	var why []string
	if now.ErrorRate-was.ErrorRate >= errorDelta && (was.ErrorRate == 0 || now.ErrorRate >= was.ErrorRate*errorRatio) {
		why = append(why, fmt.Sprintf("failing %.2f%% of calls, was %.2f%%", now.ErrorRate*100, was.ErrorRate*100))
	}
	if was.Latency.P95 > 0 && c.P95Ms >= c.P95WasMs*latencyRatio && c.P95Ms-c.P95WasMs >= latencyDeltaMs {
		why = append(why, fmt.Sprintf("p95 %.0fms, was %.0fms", c.P95Ms, c.P95WasMs))
	}
	c.Why = strings.Join(why, "; ")
	return c, len(why) > 0
}

func summarise(all []incident.Incident, week model.TimeRange, now time.Time) IncidentSummary {
	s := IncidentSummary{Worst: []IncidentLine{}}
	var resolvedTotal time.Duration
	var lines []IncidentLine
	for _, one := range all {
		if one.StartedAt.Before(week.From) || !one.StartedAt.Before(week.To) {
			continue
		}
		s.Opened++
		line := IncidentLine{
			ID: one.ID, Title: one.Title, Severity: string(one.Severity), Service: one.Service,
			Minutes: int(one.Duration(now).Minutes()), Open: one.ResolvedAt == nil,
		}
		if one.ResolvedAt != nil {
			s.Resolved++
			resolvedTotal += one.ResolvedAt.Sub(one.StartedAt)
		} else {
			s.StillOpen++
		}
		lines = append(lines, line)
	}
	if s.Resolved > 0 {
		s.MTTRMinutes = resolvedTotal.Minutes() / float64(s.Resolved)
	}
	rank := map[string]int{"critical": 0, "warning": 1, "info": 2}
	sort.SliceStable(lines, func(i, j int) bool {
		if rank[lines[i].Severity] != rank[lines[j].Severity] {
			return rank[lines[i].Severity] < rank[lines[j].Severity]
		}
		return lines[i].Minutes > lines[j].Minutes
	})
	if len(lines) > maxListed {
		lines = lines[:maxListed]
	}
	s.Worst = append(s.Worst, lines...)
	return s
}

// Text is the report as a message body in English.
func (r Report) Text() string { return r.TextIn(i18n.EN) }

// TextIn is the report as a message body: plain lines, because the channels it
// goes to (email, Slack, Telegram, a webhook) agree on nothing richer.
func (r Report) TextIn(lang i18n.Locale) string {
	var b strings.Builder
	from, to := r.From.Format("02.01"), r.To.Format("02.01.2006")
	if lang == i18n.EN {
		from, to = r.From.Format("2 Jan"), r.To.Format("2 Jan 2006")
	}
	b.WriteString(i18n.Text(lang, "say.report.week", "from", from, "to", to))
	b.WriteString("\n\n")
	b.WriteString(i18n.Text(lang, "say.report.answered", "services", strconv.Itoa(r.Services), "calls", strconv.FormatUint(uint64(r.Calls), 10)))
	b.WriteString("\n\n")

	b.WriteString(i18n.Text(lang, "say.report.worse"))
	b.WriteByte('\n')
	if len(r.Worse) == 0 {
		b.WriteString("  " + i18n.Text(lang, "say.report.worse.none") + "\n")
	}
	for _, c := range r.Worse {
		why := make([]string, 0, 2)
		for _, reason := range strings.Split(c.Why, "; ") {
			why = append(why, i18n.Reason(lang, reason))
		}
		fmt.Fprintf(&b, "  • %s — %s\n", c.Service, strings.Join(why, "; "))
	}

	i := r.Incidents
	b.WriteByte('\n')
	b.WriteString(i18n.Text(lang, "say.report.incidents", "opened", strconv.Itoa(i.Opened), "resolved", strconv.Itoa(i.Resolved), "open", strconv.Itoa(i.StillOpen)))
	if i.Resolved > 0 {
		b.WriteString(i18n.Text(lang, "say.report.mttr", "time", minutes(i.MTTRMinutes, lang)))
	}
	b.WriteString(".\n")
	for _, l := range i.Worst {
		state := i18n.Text(lang, "say.report.resolvedAfter", "time", minutes(float64(l.Minutes), lang))
		if l.Open {
			state = i18n.Text(lang, "say.report.openFor", "time", minutes(float64(l.Minutes), lang))
		}
		fmt.Fprintf(&b, "  • #%d [%s] %s — %s\n", l.ID, l.Severity, l.Title, state)
	}

	return b.String()
}

// Message is the report for a channel.
func (r Report) Message(consoleURL string, lang i18n.Locale) notify.Message {
	severity := "info"
	if r.Incidents.StillOpen > 0 {
		severity = "warning"
	}
	return notify.Message{
		Title:    i18n.Text(lang, "say.report.title"),
		Body:     r.TextIn(lang),
		Severity: severity,
		URL:      strings.TrimRight(consoleURL, "/") + "/report",
	}
}

func minutes(m float64, lang i18n.Locale) string {
	switch {
	case m < 1:
		return i18n.Text(lang, "say.report.underMinute")
	case m < 90:
		return i18n.Text(lang, "say.report.minutes", "n", fmt.Sprintf("%.0f", m))
	default:
		return i18n.Text(lang, "say.report.hours", "n", fmt.Sprintf("%.1f", m/60))
	}
}
