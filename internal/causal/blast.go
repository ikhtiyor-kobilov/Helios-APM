package causal

import (
	"fmt"
	"sort"

	"github.com/helios-io/helios/internal/model"
)

// Blast radius: everything one incident is touching.
//
// The counts are the point. An operator triages on "eight services" long
// before they read which eight, and a list with no count on it cannot be
// triaged at all. The lists are bounded and the counts are not: a hundred
// affected endpoints is a number worth knowing and a hundred names is a wall.

// maxListed is how many names each list carries. Beyond this the count is the
// useful part and the names are noise.
const maxListed = 50

// BlastCounts are the aggregates the store counted. They are passed in rather
// than derived from the events, because "how many requests failed" is a
// question for the database that holds the spans, not for a sample of events
// that happens to be in memory.
type BlastCounts struct {
	Traces          uint64
	Requests        uint64
	Errors          uint64
	Timeouts        uint64
	AffectedUsers   uint64
	LatencyImpactNS int64
}

// BlastRadius folds the events and the counted aggregates into one answer.
//
// When the counts are absent — no store, or a store that could not answer —
// the errors and timeouts are counted from the events instead, and the trace
// and request counts stay zero rather than being invented. A zero the console
// can render as "not counted" is better than a plausible wrong number.
func BlastRadius(events []model.SignalEvent, counts BlastCounts) model.BlastRadius {
	services := map[string]struct{}{}
	endpoints := map[string]struct{}{}
	dependencies := map[string]struct{}{}
	traces := map[string]struct{}{}

	var errors, timeouts uint64
	for _, e := range events {
		if e.Service != "" {
			services[e.Service] = struct{}{}
		}
		if e.Endpoint != "" {
			endpoints[e.Endpoint] = struct{}{}
		}
		if e.Dependency != "" {
			dependencies[e.Dependency] = struct{}{}
		}
		if e.TraceID != "" {
			traces[e.TraceID] = struct{}{}
		}
		switch e.Type {
		case model.EventTimeout:
			timeouts++
		case model.EventError, model.EventDependencyFailure:
			errors++
		}
	}

	radius := model.BlastRadius{
		Services:        namesOf(services),
		Endpoints:       namesOf(endpoints),
		Dependencies:    namesOf(dependencies),
		ServiceCount:    len(services),
		EndpointCount:   len(endpoints),
		TraceCount:      counts.Traces,
		RequestCount:    counts.Requests,
		ErrorCount:      counts.Errors,
		TimeoutCount:    counts.Timeouts,
		AffectedUsers:   counts.AffectedUsers,
		InfrastructureN: len(dependencies),
		LatencyImpactNS: counts.LatencyImpactNS,
	}
	if radius.TraceCount == 0 {
		radius.TraceCount = uint64(len(traces))
	}
	if radius.ErrorCount == 0 {
		radius.ErrorCount = errors
	}
	if radius.TimeoutCount == 0 {
		radius.TimeoutCount = timeouts
	}
	radius.Summary = summarizeBlast(radius)
	radius.SummaryPhrase = blastPhrase(radius)
	return radius
}

func namesOf(set map[string]struct{}) []string {
	out := make([]string, 0, len(set))
	for name := range set {
		out = append(out, name)
	}
	sort.Strings(out)
	if len(out) > maxListed {
		out = out[:maxListed]
	}
	return out
}

func summarizeBlast(r model.BlastRadius) string {
	summary := fmt.Sprintf("%s across %s",
		plural(r.ServiceCount, "service", "services"),
		plural(r.EndpointCount, "endpoint", "endpoints"))
	if r.ErrorCount > 0 {
		summary += fmt.Sprintf(", %s", plural(int(r.ErrorCount), "error", "errors"))
	}
	if r.TimeoutCount > 0 {
		summary += fmt.Sprintf(" and %s", plural(int(r.TimeoutCount), "timeout", "timeouts"))
	}
	return summary
}

func plural(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %s", n, many)
}

// blastPhrase picks the sentence by which counts are non-zero: a template
// cannot drop its own clause, and "0 timeouts" is noise.
func blastPhrase(r model.BlastRadius) *model.Phrase {
	key := "say.blast"
	switch {
	case r.ErrorCount > 0 && r.TimeoutCount > 0:
		key += ".errorsTimeouts"
	case r.ErrorCount > 0:
		key += ".errors"
	case r.TimeoutCount > 0:
		key += ".timeouts"
	}
	return model.Say(key, "services", r.ServiceCount, "endpoints", r.EndpointCount,
		"errors", r.ErrorCount, "timeouts", r.TimeoutCount)
}
