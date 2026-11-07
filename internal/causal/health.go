package causal

import (
	"fmt"
	"math"

	"github.com/helios-io/helios/internal/model"
)

// Service health as one number, with the four numbers it came from.
//
// A single score is what a list of a hundred services needs to be sortable.
// The breakdown is what stops it being a horoscope: 78 means nothing until it
// says which of availability, latency, errors and dependencies gave up the 22.

// HealthWeights are the shares of the score. The defaults are the request's:
// availability 30, latency 25, error rate 25, dependencies 20.
type HealthWeights struct {
	Availability float64 `json:"availability"`
	Latency      float64 `json:"latency"`
	ErrorRate    float64 `json:"error_rate"`
	Dependencies float64 `json:"dependencies"`
}

func DefaultHealthWeights() HealthWeights {
	return HealthWeights{Availability: 30, Latency: 25, ErrorRate: 25, Dependencies: 20}
}

// HealthInput is one service's current state against its own normal.
type HealthInput struct {
	Service string
	// SuccessRate is the share of minutes in which the service answered at all,
	// not of requests. It is separate from ErrorRate because a service that
	// answers 500 quickly is available and broken, and those are different
	// failures.
	SuccessRate float64
	// LatencyP95NS and BaselineP95NS are compared as a ratio, so a service
	// whose normal p95 is 2ms and one whose normal is 2s are graded the same
	// way.
	LatencyP95NS, BaselineP95NS  uint64
	ErrorRate, BaselineErrorRate float64
	// DependencyHealth is the mean health of what it calls, 0..1. Negative
	// means it has no dependencies, which is not a deduction.
	DependencyHealth float64
	// Saturation is the worst resource utilisation observed, 0..1. It does not
	// have its own weight: a saturated resource shows up as latency and errors
	// within seconds, and counting it twice would double-punish it. It is
	// carried into the detail so the number is visible.
	Saturation float64
	// RecentAnomalies is how many confirmed anomalies the window held. It caps
	// the score rather than scoring: a service with four anomalies is not
	// healthy however good its averages look.
	RecentAnomalies int
	Weights         HealthWeights
}

// latencyBudget is the ratio at which latency scores zero. Three times the
// baseline is where a timeout budget usually gives out.
const latencyBudget = 3.0

// errorBudget is the error rate at which the error factor scores zero.
const errorBudget = 0.05

// Health scores one service out of 100.
func Health(in HealthInput) model.HealthScore {
	if in.Weights == (HealthWeights{}) {
		in.Weights = DefaultHealthWeights()
	}

	availability := clamp01(in.SuccessRate)
	latency := latencyHealth(in.LatencyP95NS, in.BaselineP95NS)
	errors := clamp01(1 - in.ErrorRate/errorBudget)

	factors := []model.HealthFactor{
		{Name: "availability", Weight: in.Weights.Availability, Value: availability,
			Detail: fmt.Sprintf("it answered in %.0f%% of the minutes since it first appeared", availability*100)},
		{Name: "latency", Weight: in.Weights.Latency, Value: latency,
			Detail: latencyDetail(in.LatencyP95NS, in.BaselineP95NS)},
		{Name: "error_rate", Weight: in.Weights.ErrorRate, Value: errors,
			Detail: fmt.Sprintf("%.2f%% errors against a %.2f%% baseline", in.ErrorRate*100, in.BaselineErrorRate*100)},
	}

	// A service with no dependencies is not penalised for the ones it does not
	// have: its share is redistributed across the other three.
	if in.DependencyHealth >= 0 {
		factors = append(factors, model.HealthFactor{
			Name: "dependencies", Weight: in.Weights.Dependencies, Value: clamp01(in.DependencyHealth),
			Detail: fmt.Sprintf("its dependencies average %.0f%% health", clamp01(in.DependencyHealth)*100),
		})
	}

	var total, earned float64
	for i := range factors {
		factors[i].Earned = math.Round(factors[i].Weight*factors[i].Value*10) / 10
		total += factors[i].Weight
		earned += factors[i].Earned
	}
	score := 0.0
	if total > 0 {
		score = math.Round(earned/total*1000) / 10
	}

	// The cap. Averages hide episodes: a service that was completely down for
	// ninety seconds of a fifteen-minute window still averages well.
	if in.RecentAnomalies > 0 {
		ceiling := 100 - float64(in.RecentAnomalies)*10
		if ceiling < 40 {
			ceiling = 40
		}
		if score > ceiling {
			score = ceiling
			factors = append(factors, model.HealthFactor{
				Name: "recent_anomalies", Weight: 0, Value: 0, Earned: 0,
				Detail: fmt.Sprintf("capped at %.0f by %s in this window",
					ceiling, plural(in.RecentAnomalies, "confirmed anomaly", "confirmed anomalies")),
			})
		}
	}
	if in.Saturation > 0 {
		factors = append(factors, model.HealthFactor{
			Name: "saturation", Weight: 0, Value: clamp01(in.Saturation), Earned: 0,
			Detail: fmt.Sprintf("its busiest resource is at %.0f%%", clamp01(in.Saturation)*100),
		})
	}

	return model.HealthScore{
		Service: in.Service,
		Score:   score,
		Level:   healthLevel(score),
		Factors: factors,
		Summary: fmt.Sprintf("%.0f out of 100, %s", score, healthLead(factors)),
	}
}

func latencyHealth(current, baseline uint64) float64 {
	if baseline == 0 {
		// No baseline to compare against. Reporting perfect health would be a
		// lie and reporting none would drag the score down for a service that
		// has simply not been running long; half is the honest middle.
		return 0.5
	}
	ratio := float64(current) / float64(baseline)
	if ratio <= 1 {
		return 1
	}
	return clamp01(1 - (ratio-1)/(latencyBudget-1))
}

func latencyDetail(current, baseline uint64) string {
	if baseline == 0 {
		return "no latency baseline has been established yet"
	}
	return fmt.Sprintf("p95 is %.1f× its baseline", float64(current)/float64(baseline))
}

func healthLevel(score float64) model.AnomalySeverity {
	switch {
	case score >= 90:
		return model.SeverityNone
	case score >= 75:
		return model.SeverityLow
	case score >= 50:
		return model.SeverityMedium
	case score >= 25:
		return model.SeverityHigh
	default:
		return model.SeverityCritical
	}
}

// healthLead names the factor that gave up the most, which is the one to look
// at first.
func healthLead(factors []model.HealthFactor) string {
	var worst model.HealthFactor
	lost := -1.0
	for _, f := range factors {
		if f.Weight == 0 {
			continue
		}
		if given := f.Weight - f.Earned; given > lost {
			worst, lost = f, given
		}
	}
	if lost <= 0.5 {
		return "nothing is degraded"
	}
	return "held back by " + worst.Name
}

func clamp01(v float64) float64 {
	switch {
	case v < 0:
		return 0
	case v > 1:
		return 1
	default:
		return v
	}
}
