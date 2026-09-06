package causal

import (
	"fmt"
	"math"
	"sort"

	"github.com/helios-io/helios/internal/model"
)

// Service DNA: what normal looks like for one service, and how far today is
// from it.
//
// "The p95 is 920ms" is not actionable without "and it is normally 180". Every
// dashboard in existence shows the first; this is the second, and it is
// computed from the service's own history rather than from a threshold
// somebody guessed at, because the right threshold for a batch job and for a
// checkout API are three orders of magnitude apart.

// bandSigma is how wide the normal band is. Two standard deviations either
// side of the reference mean covers about 95% of a normal series, which means
// a service with genuinely noisy latency is not reported as changed every
// afternoon.
const bandSigma = 2.0

// bandFloorRatio keeps the band from collapsing on a series that barely moves.
// Without it, a metric that sat at exactly 100 for a week would report a change
// at 101.
const bandFloorRatio = 0.05

// DNAMeasureInput is one dimension of behaviour: its history and where it is
// now.
type DNAMeasureInput struct {
	Name string
	Unit string
	// Reference is the trailing history the band is computed from.
	Reference []float64
	Current   float64
	// Direction says which way is bad: up for latency and errors, down for
	// throughput and success rate, both when either is worth knowing.
	Direction int
}

// DNAInput is one service's profile request.
type DNAInput struct {
	Service     string
	Environment string
	Reference   model.TimeRange
	Current     model.TimeRange
	Measures    []DNAMeasureInput
}

// DNA compares current behaviour against the service's own baseline.
func DNA(in DNAInput) model.ServiceDNA {
	profile := model.ServiceDNA{
		Service:     in.Service,
		Environment: in.Environment,
		Reference:   in.Reference,
		Current:     in.Current,
		Measures:    make([]model.DNAMeasure, 0, len(in.Measures)),
	}

	var changed []string
	for _, m := range in.Measures {
		measure := model.DNAMeasure{Name: m.Name, Unit: m.Unit, Current: m.Current}
		if len(m.Reference) == 0 {
			// No history: no band, and therefore no claim that anything
			// changed. A service seen for the first time is not anomalous.
			profile.Measures = append(profile.Measures, measure)
			continue
		}

		mu, sigma := meanStdDev(m.Reference)
		width := math.Max(bandSigma*sigma, math.Abs(mu)*bandFloorRatio)
		measure.Baseline = round4(mu)
		measure.LowBand = round4(mu - width)
		measure.HighBand = round4(mu + width)
		if mu != 0 {
			measure.ChangeRatio = round4(m.Current / mu)
		}

		switch m.Direction {
		case DirectionUp:
			measure.Changed = m.Current > measure.HighBand
		case DirectionDown:
			measure.Changed = m.Current < measure.LowBand
		default:
			measure.Changed = m.Current > measure.HighBand || m.Current < measure.LowBand
		}
		if measure.Changed {
			changed = append(changed, m.Name)
		}
		profile.Measures = append(profile.Measures, measure)
	}

	sort.Strings(changed)
	profile.Changed = len(changed) > 0
	profile.Summary = summarizeDNA(in.Service, changed, profile.Measures)
	return profile
}

func summarizeDNA(service string, changed []string, measures []model.DNAMeasure) string {
	if len(changed) == 0 {
		return fmt.Sprintf("%s is behaving as it normally does", service)
	}
	// The largest departure leads, because it is the one worth reading first.
	var worst model.DNAMeasure
	var worstRatio float64
	for _, m := range measures {
		if !m.Changed || m.Baseline == 0 {
			continue
		}
		if ratio := math.Abs(m.Current/m.Baseline - 1); ratio > worstRatio {
			worst, worstRatio = m, ratio
		}
	}
	if worst.Name == "" {
		return fmt.Sprintf("%s behaviour changed: %s", service, joinNames(changed))
	}
	return fmt.Sprintf("%s behaviour changed: %s is %s against a baseline of %s (%s)",
		service, worst.Name, formatValue(worst.Current), formatValue(worst.Baseline), joinNames(changed))
}

func round4(v float64) float64 { return math.Round(v*10000) / 10000 }
