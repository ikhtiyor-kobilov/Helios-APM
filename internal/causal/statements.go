package causal

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// Statements. A database that got slow without erroring produces no error
// span, and one that went from 5ms to 300ms never crosses the one-second line
// the failure events are cut at — so the database never reached the timeline
// and could never be named. Here each statement is compared with itself: the
// same shape, from the same service, in the window and in the baseline.

const (
	// statementMinCalls is how many calls a side needs before it says
	// anything. Fewer is an anecdote.
	statementMinCalls = 5

	// statementSlowFactor matches the transactions' "slow" grade: three times
	// what the same thing normally costs.
	statementSlowFactor = 3.0

	// statementMinShiftNS is the least the p95 has to have grown by. A ratio
	// over a tenth of a millisecond is scheduler noise, not something any
	// request is waiting on.
	statementMinShiftNS = 20 * uint64(time.Millisecond)

	// statementCallsFactor and statementMinCallsPerTrace describe an N+1: the
	// statement made several times as often per request, and often enough
	// per request that the count is the cost.
	statementCallsFactor      = 3.0
	statementMinCallsPerTrace = 10.0

	// statementRepeatedPerTrace is the absolute line: this many calls of one
	// statement in an average request is a loop, with or without a baseline.
	// It is twice the amplified minimum because it has no change to back it up.
	statementRepeatedPerTrace = 20.0

	// A statement is failing when at least this share of its calls failed,
	// at least this many times its baseline share.
	statementMinErrorRate   = 0.05
	statementErrorFactor    = 3.0
	statementMinErrorsCount = 3

	// statementNewSlowNS is how slow a statement the baseline never made has
	// to be to count as evidence rather than only be listed. With no baseline
	// there is no ratio, so this one is absolute.
	statementNewSlowNS = 100 * uint64(time.Millisecond)

	// statementStep is the resolution every detector in the investigation
	// reads at, and so the resolution a statement's event is stamped at.
	statementStep = time.Minute

	// statementSummaryLen bounds the statement inside a sentence.
	statementSummaryLen = 120
)

// StatementSlowFactor is exported for the store, which needs the same factor
// to find the first call that crossed it.
const StatementSlowFactor = statementSlowFactor

// GradeStatements keeps the statements that moved, with what moved about
// them, ranked by how much extra time they cost.
func GradeStatements(shifts []model.StatementShift) []model.StatementFinding {
	// A statement is only "new" against a database the baseline called. One
	// that only started reporting has no history for anything.
	observed := map[string]bool{}
	for _, s := range shifts {
		if s.BaselineCalls > 0 {
			observed[s.Service+"\x00"+s.Dependency] = true
		}
	}

	out := make([]model.StatementFinding, 0, len(shifts))
	for _, s := range shifts {
		if s.Calls < statementMinCalls {
			continue
		}
		f := model.StatementFinding{StatementShift: s, ErrorRate: ratio(s.Errors, s.Calls)}
		baselined := s.BaselineCalls >= statementMinCalls

		if s.BaselineCalls == 0 && observed[s.Service+"\x00"+s.Dependency] {
			f.Verdicts = append(f.Verdicts, model.StatementNew)
		}
		if baselined && s.BaselineP95NS > 0 {
			f.LatencyRatio = float64(s.P95NS) / float64(s.BaselineP95NS)
			if f.LatencyRatio >= statementSlowFactor && s.P95NS-s.BaselineP95NS >= statementMinShiftNS {
				f.Verdicts = append(f.Verdicts, model.StatementSlower)
			}
		}
		if baselined && s.Traces > 0 && s.BaselineTraces > 0 {
			now := float64(s.Calls) / float64(s.Traces)
			before := float64(s.BaselineCalls) / float64(s.BaselineTraces)
			f.CallsRatio = now / before
			if f.CallsRatio >= statementCallsFactor && now >= statementMinCallsPerTrace {
				f.Verdicts = append(f.Verdicts, model.StatementAmplified)
			}
		}
		if !f.Has(model.StatementAmplified) && s.Traces > 0 && float64(s.Calls)/float64(s.Traces) >= statementRepeatedPerTrace {
			f.Verdicts = append(f.Verdicts, model.StatementRepeated)
		}
		if s.Errors >= statementMinErrorsCount && f.ErrorRate >= statementMinErrorRate {
			before := ratio(s.BaselineErrors, s.BaselineCalls)
			if before == 0 || f.ErrorRate >= statementErrorFactor*before {
				f.Verdicts = append(f.Verdicts, model.StatementFailing)
			}
		}
		if len(f.Verdicts) == 0 {
			continue
		}
		f.Summary = statementSummary(f)
		f.SummaryPhrase = statementPhrase(f)
		out = append(out, f)
	}

	sort.SliceStable(out, func(i, j int) bool { return extraTime(out[i]) > extraTime(out[j]) })
	return out
}

// StatementEvents turns the findings that are evidence into timeline events
// against the database, which is what lets the database be a candidate.
// Failing statements are left out: their error spans are already events.
func StatementEvents(findings []model.StatementFinding, environment string) []model.SignalEvent {
	out := make([]model.SignalEvent, 0, len(findings))
	for _, f := range findings {
		detector, severity, ok := statementEvidence(f)
		if !ok {
			continue
		}
		at := f.FirstSlowAt
		if at.IsZero() {
			at = f.FirstAt
		}
		// Stamped with its minute, as the detectors stamp an anomaly. Their
		// minute starts before any instant inside it, so a statement stamped
		// at its instant would read as having moved after a service that
		// slowed in the same minute, because of it.
		at = at.Truncate(statementStep)
		attrs := map[string]string{"db.statement": f.Statement}
		attrs = withSystem(attrs, "db.system", f.DBSystem)
		event := model.SignalEvent{
			Timestamp:   at.UTC(),
			Type:        model.EventDBSlowQuery,
			Severity:    severity,
			TraceID:     f.SampleTrace,
			Service:     f.Service,
			Environment: environment,
			Dependency:  f.Dependency,
			DurationNS:  f.P95NS,
			Detector:    detector,
			Message:     f.Summary,
			Attributes:  attrs,
		}
		switch detector {
		case "statement_calls_per_trace":
			event.Value = float64(f.Calls) / float64(f.Traces)
			event.Baseline = float64(f.BaselineCalls) / float64(f.BaselineTraces)
			event.Deviation = f.CallsRatio
		default:
			event.Value = nsToMS(f.P95NS)
			event.Baseline = nsToMS(f.BaselineP95NS)
			event.Deviation = f.LatencyRatio
		}
		out = append(out, event.DeriveID())
	}
	return out
}

// statementEvidence says whether a finding is evidence, and of what.
func statementEvidence(f model.StatementFinding) (detector string, severity model.AnomalySeverity, ok bool) {
	switch {
	case f.Has(model.StatementSlower):
		return "statement_p95_ms", severityOfRatio(f.LatencyRatio), true
	case f.Has(model.StatementAmplified):
		return "statement_calls_per_trace", severityOfRatio(f.CallsRatio), true
	case f.Has(model.StatementNew) && f.P95NS >= statementNewSlowNS:
		return "statement_new_p95_ms", model.SeverityMedium, true
	}
	return "", "", false
}

func severityOfRatio(r float64) model.AnomalySeverity {
	if r >= 10 {
		return model.SeverityHigh
	}
	return model.SeverityMedium
}

// extraTime is what a statement cost over what it used to: the ranking an
// operator wants, because a statement slower by 2x taken a million times is
// worse than one slower by 50x taken twice.
func extraTime(f model.StatementFinding) float64 {
	now := float64(f.Calls) * float64(f.P95NS)
	if f.BaselineCalls == 0 || f.BaselineTraces == 0 || f.Traces == 0 {
		return now
	}
	// The baseline at this window's request volume.
	perTrace := float64(f.BaselineCalls) / float64(f.BaselineTraces)
	before := perTrace * float64(f.Traces) * float64(f.BaselineP95NS)
	return now - before
}

func statementSummary(f model.StatementFinding) string {
	parts := make([]string, 0, len(f.Verdicts))
	for _, v := range f.Verdicts {
		switch v {
		case model.StatementSlower:
			parts = append(parts, fmt.Sprintf("p95 %s → %s (%.0f×)",
				formatNS(f.BaselineP95NS), formatNS(f.P95NS), f.LatencyRatio))
		case model.StatementAmplified:
			parts = append(parts, fmt.Sprintf("%.1f → %.1f calls per request (%.0f×)",
				float64(f.BaselineCalls)/float64(f.BaselineTraces), float64(f.Calls)/float64(f.Traces), f.CallsRatio))
		case model.StatementRepeated:
			parts = append(parts, fmt.Sprintf("%.1f calls per request", float64(f.Calls)/float64(f.Traces)))
		case model.StatementFailing:
			parts = append(parts, fmt.Sprintf("%.1f%% of calls failed", f.ErrorRate*100))
		case model.StatementNew:
			parts = append(parts, fmt.Sprintf("not made before this window, p95 %s", formatNS(f.P95NS)))
		}
	}
	return fmt.Sprintf("%s → %s: %s — %s", f.Service, f.Dependency, shorten(f.Statement), strings.Join(parts, "; "))
}

// statementPhrase is statementSummary for the console, one phrase per verdict.
func statementPhrase(f model.StatementFinding) *model.Phrase {
	parts := make([]*model.Phrase, 0, len(f.Verdicts))
	for _, v := range f.Verdicts {
		switch v {
		case model.StatementSlower:
			parts = append(parts, model.Say("say.statement.slower",
				"from_ns", f.BaselineP95NS, "to_ns", f.P95NS, "ratio_x", math.Round(f.LatencyRatio)))
		case model.StatementAmplified:
			parts = append(parts, model.Say("say.statement.amplified",
				"from", math.Round(float64(f.BaselineCalls)/float64(f.BaselineTraces)*10)/10,
				"to", math.Round(float64(f.Calls)/float64(f.Traces)*10)/10, "ratio_x", math.Round(f.CallsRatio)))
		case model.StatementRepeated:
			parts = append(parts, model.Say("say.statement.repeated",
				"to", math.Round(float64(f.Calls)/float64(f.Traces)*10)/10))
		case model.StatementFailing:
			parts = append(parts, model.Say("say.statement.failing", "rate_ratio", f.ErrorRate))
		case model.StatementNew:
			parts = append(parts, model.Say("say.statement.new", "p95_ns", f.P95NS))
		}
	}
	return model.Say("say.statement", "service", f.Service, "dependency", f.Dependency,
		"statement", shorten(f.Statement), "verdicts", parts)
}

func shorten(s string) string {
	r := []rune(s)
	if len(r) <= statementSummaryLen {
		return s
	}
	return string(r[:statementSummaryLen-1]) + "…"
}

func formatNS(ns uint64) string {
	switch {
	case ns >= uint64(time.Second):
		return fmt.Sprintf("%.2fs", float64(ns)/float64(time.Second))
	case ns >= uint64(time.Millisecond):
		return fmt.Sprintf("%.0fms", nsToMS(ns))
	default:
		return fmt.Sprintf("%.2fms", nsToMS(ns))
	}
}

func nsToMS(ns uint64) float64 { return float64(ns) / float64(time.Millisecond) }

func ratio(part, whole uint64) float64 {
	if whole == 0 {
		return 0
	}
	return float64(part) / float64(whole)
}
