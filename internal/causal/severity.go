package causal

import (
	"fmt"
	"math"

	"github.com/helios-io/helios/internal/model"
)

// Incident severity, computed rather than declared.
//
// Phase 12's alert severity is a field on a rule: somebody decided in advance
// that this condition is a warning. That is the right model for an alert and
// the wrong one for an incident, because the same condition on a Friday
// afternoon across eight services is not the same event as on one service at
// 4am. This grades what actually happened, and shows its arithmetic so the
// grade can be argued with.

// SeverityWeights are the points each factor contributes. They sum to 100, so
// the score is directly readable.
type SeverityWeights struct {
	ErrorRate           float64 `json:"error_rate"`
	AffectedServices    float64 `json:"affected_services"`
	AffectedEndpoints   float64 `json:"affected_endpoints"`
	LatencyDegradation  float64 `json:"latency_degradation"`
	DependencyCritical  float64 `json:"dependency_criticality"`
	UserImpact          float64 `json:"user_impact"`
	RecoveryOutstanding float64 `json:"recovery_outstanding"`
}

// DefaultSeverityWeights weights breadth over depth: one service at 100% is
// bad, and six services at 8% is usually worse, because the second is the one
// that reaches customers who were not doing the affected thing.
func DefaultSeverityWeights() SeverityWeights {
	return SeverityWeights{
		ErrorRate:           25,
		AffectedServices:    20,
		AffectedEndpoints:   10,
		LatencyDegradation:  15,
		DependencyCritical:  10,
		UserImpact:          10,
		RecoveryOutstanding: 10,
	}
}

// SeverityInput is what grading needs.
type SeverityInput struct {
	Blast model.BlastRadius
	// ErrorRate and BaselineErrorRate are fractions, not percentages.
	ErrorRate         float64
	BaselineErrorRate float64
	// LatencyRatio is current p95 over its baseline. 1 is unchanged.
	LatencyRatio float64
	// TotalServices is how many services the instance has, so "eight
	// affected" is graded against an estate of ten differently from one of
	// three hundred. Zero falls back to a fixed scale.
	TotalServices int
	// Tier is the registry's criticality of the root component: 0 is the most
	// critical and 5 the least. Negative means unknown.
	Tier int
	// Recovered is whether the signals have returned to normal.
	Recovered bool
	Weights   SeverityWeights
}

// referenceEstate is the assumed estate size when the instance does not say.
// Ten services is a small deployment, which is the conservative assumption:
// it grades a given count as *more* severe rather than less.
const referenceEstate = 10

// GradeSeverity scores an incident and buckets it.
func GradeSeverity(in SeverityInput) model.IncidentSeverity {
	if in.Weights == (SeverityWeights{}) {
		in.Weights = DefaultSeverityWeights()
	}
	estate := in.TotalServices
	if estate <= 0 {
		estate = referenceEstate
	}

	factors := []model.SeverityBreakdown{
		factor("error_rate", in.Weights.ErrorRate, saturating(in.ErrorRate, 0.10),
			fmt.Sprintf("%.1f%% of requests are failing, against a baseline of %.1f%%",
				in.ErrorRate*100, in.BaselineErrorRate*100)),
		factor("affected_services", in.Weights.AffectedServices,
			saturating(float64(in.Blast.ServiceCount)/float64(estate), 0.5),
			servicesWhy(in.Blast.ServiceCount, in.TotalServices)),
		factor("affected_endpoints", in.Weights.AffectedEndpoints,
			saturating(float64(in.Blast.EndpointCount), 25),
			fmt.Sprintf("%d endpoints are affected", in.Blast.EndpointCount)),
		factor("latency_degradation", in.Weights.LatencyDegradation,
			saturating(math.Max(0, in.LatencyRatio-1), 3),
			fmt.Sprintf("p95 latency is %.1f× its baseline", math.Max(in.LatencyRatio, 0))),
		factor("dependency_criticality", in.Weights.DependencyCritical, tierValue(in.Tier),
			tierWhy(in.Tier)),
		factor("user_impact", in.Weights.UserImpact,
			saturating(float64(in.Blast.AffectedUsers), 1000),
			usersWhy(in.Blast.AffectedUsers)),
		factor("recovery_outstanding", in.Weights.RecoveryOutstanding, recoveryValue(in.Recovered),
			recoveryWhy(in.Recovered)),
	}

	var score float64
	for _, f := range factors {
		score += f.Earned
	}
	score = math.Round(score*10) / 10

	// The same reasons as phrases for the console, keyed by factor so the
	// list above stays the one place the arithmetic lives.
	phrases := map[string]*model.Phrase{
		"error_rate": model.Say("say.severityWhy.errorRate",
			"rate_ratio", in.ErrorRate, "baseline_ratio", in.BaselineErrorRate),
		"affected_services":    servicesPhrase(in.Blast.ServiceCount, in.TotalServices),
		"affected_endpoints":   model.Say("say.severityWhy.endpoints", "count", in.Blast.EndpointCount),
		"latency_degradation":  model.Say("say.severityWhy.latency", "ratio_x", math.Max(in.LatencyRatio, 0)),
		"user_impact":          model.Say("say.severityWhy.users", "count", in.Blast.AffectedUsers),
		"recovery_outstanding": model.Say("say.severityWhy.notRecovered"),
	}
	if in.Tier < 0 {
		phrases["dependency_criticality"] = model.Say("say.severityWhy.noTier")
	} else {
		phrases["dependency_criticality"] = model.Say("say.severityWhy.tier", "tier", in.Tier)
	}
	if in.Blast.AffectedUsers == 0 {
		phrases["user_impact"] = model.Say("say.severityWhy.noUsers")
	}
	if in.Recovered {
		phrases["recovery_outstanding"] = model.Say("say.severityWhy.recovered")
	}
	lead := factors[0]
	for i := range factors {
		factors[i].WhyPhrase = phrases[factors[i].Factor]
		if factors[i].Earned > lead.Earned {
			lead = factors[i]
		}
	}

	level := bucket(score)
	return model.IncidentSeverity{
		Level:   level,
		Score:   score,
		Factors: factors,
		Summary: fmt.Sprintf("%s: %.0f out of 100, led by %s", level, score, leadingFactor(factors)),
		SummaryPhrase: model.Say("say.severity.summary", "level", model.Term("say.severity."+string(level)),
			"score", math.Round(score), "factor", model.Term("say.factor."+lead.Factor)),
	}
}

func factor(name string, weight, value float64, why string) model.SeverityBreakdown {
	return model.SeverityBreakdown{
		Factor: name, Weight: weight, Value: value,
		Earned: math.Round(weight*value*10) / 10, Why: why,
	}
}

// saturating maps a measurement onto 0..1 against the level at which it is
// already as bad as it needs to be. A 10% error rate and a 60% error rate are
// both a full-marks outage; grading them differently would only ever move an
// incident that is already critical.
func saturating(value, full float64) float64 {
	if full <= 0 || value <= 0 {
		return 0
	}
	return math.Min(1, value/full)
}

// tierValue maps the registry's criticality onto the factor. Tier 0 is a
// service the business stops without.
func tierValue(tier int) float64 {
	if tier < 0 {
		return 0
	}
	if tier > 5 {
		tier = 5
	}
	return float64(5-tier) / 5
}

func tierWhy(tier int) string {
	if tier < 0 {
		return "the root component has no tier in the service registry"
	}
	return fmt.Sprintf("the root component is tier %d", tier)
}

func usersWhy(users uint64) string {
	if users == 0 {
		return "no user count was available for this window"
	}
	return fmt.Sprintf("%d users made an affected request", users)
}

// servicesWhy says how many services are affected, and out of how many only
// when the window's services were counted: the fixed scale the score falls back
// to is not a number anybody measured, so it is not printed as one.
func servicesWhy(affected, total int) string {
	if total <= 0 {
		return fmt.Sprintf("%d services are affected; the services in this window could not be counted", affected)
	}
	return fmt.Sprintf("%d of the %d services in this window are affected", affected, total)
}

func servicesPhrase(affected, total int) *model.Phrase {
	if total <= 0 {
		return model.Say("say.severityWhy.servicesUncounted", "count", affected)
	}
	return model.Say("say.severityWhy.services", "count", affected, "total", total)
}

func recoveryValue(recovered bool) float64 {
	if recovered {
		return 0
	}
	return 1
}

func recoveryWhy(recovered bool) string {
	if recovered {
		return "the signals have returned to their baselines"
	}
	return "the signals have not returned to their baselines"
}

// bucket turns the score into the four words an operator triages on.
//
// The thresholds are round numbers on purpose: an incident that scores 59.4
// and one that scores 60.1 are the same incident, and the only thing a precise
// boundary would add is an argument about it.
func bucket(score float64) model.AnomalySeverity {
	switch {
	case score >= 75:
		return model.SeverityCritical
	case score >= 50:
		return model.SeverityHigh
	case score >= 25:
		return model.SeverityMedium
	default:
		return model.SeverityLow
	}
}

func leadingFactor(factors []model.SeverityBreakdown) string {
	var best model.SeverityBreakdown
	for _, f := range factors {
		if f.Earned > best.Earned {
			best = f
		}
	}
	if best.Factor == "" {
		return "nothing in particular"
	}
	return best.Factor
}
