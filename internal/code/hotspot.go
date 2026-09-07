package code

import (
	"fmt"
	"math"
	"sort"
	"time"
)

// The hotspot engine.
//
// Every runtime-active source location gets a score out of 100, made of four
// terms whose weights come straight from the product spec:
//
//	error concentration     40
//	latency concentration   25
//	execution frequency     15
//	recent code change      20
//
// Concentration, not absolute counts. A location with 200 errors in a service
// that produced 210 is the incident; the same 200 in a service that produced
// two million is background. Every component is stored beside the total, so a
// developer who disagrees with a ranking can see which term produced it —
// which is the whole reason the weights are fixed and visible rather than
// tuned.

// LocationStats is the measured runtime behaviour of one source location.
// Everything in it is counted, never estimated.
type LocationStats struct {
	File     string `json:"file"`
	Line     int    `json:"line"`
	Function string `json:"function,omitempty"`
	Symbol   string `json:"symbol,omitempty"`

	// Errors and Executions are counts over the analysis window.
	Errors     int `json:"errors"`
	Executions int `json:"executions"`
	// LatencyNS is the total time attributed to this location over the window.
	// Total rather than average: what a hotspot list answers is "where did the
	// wall-clock go", and an average hides a rare call that costs seconds.
	LatencyNS float64 `json:"latency_ns"`

	// LastChange is when the line last changed, from Git. Zero means unknown,
	// which scores zero rather than defaulting to "recent".
	LastChange time.Time `json:"last_change,omitzero"`
}

// Hotspot is one scored location.
type Hotspot struct {
	LocationStats

	Score          float64 `json:"hotspot_score"`
	ErrorScore     float64 `json:"runtime_error_score"`
	LatencyScore   float64 `json:"latency_score"`
	FrequencyScore float64 `json:"frequency_score"`
	ChangeScore    float64 `json:"change_score"`

	// Grade is the console's traffic light: 🔥, 🟡 or 🟢.
	Grade       string `json:"grade"`
	Explanation string `json:"explanation"`
}

// The weights. Exported as constants so a test — and a reader — can check the
// arithmetic against the spec rather than against the implementation.
const (
	WeightError     = 40.0
	WeightLatency   = 25.0
	WeightFrequency = 15.0
	WeightChange    = 20.0

	// ChangeHalfLife is how fast the recency term decays. Two weeks: a change
	// from this morning is the first thing to look at, one from last quarter
	// is not evidence of anything.
	ChangeHalfLife = 14 * 24 * time.Hour
)

// HotspotOptions bounds the scoring window.
type HotspotOptions struct {
	Now time.Time
	// MinExecutions drops locations too rarely executed for a ratio to mean
	// anything. One error out of one execution is 100% of nothing.
	MinExecutions int
}

// Hotspots scores and ranks locations, hottest first.
func Hotspots(stats []LocationStats, opts HotspotOptions) []Hotspot {
	if opts.Now.IsZero() {
		opts.Now = time.Now()
	}
	totalErrors, totalExecutions, totalLatency := 0.0, 0.0, 0.0
	for _, item := range stats {
		totalErrors += float64(item.Errors)
		totalExecutions += float64(item.Executions)
		totalLatency += item.LatencyNS
	}

	hotspots := make([]Hotspot, 0, len(stats))
	for _, item := range stats {
		if opts.MinExecutions > 0 && item.Executions < opts.MinExecutions && item.Errors == 0 {
			continue
		}
		hotspot := Hotspot{LocationStats: item}
		hotspot.ErrorScore = WeightError * share(float64(item.Errors), totalErrors)
		hotspot.LatencyScore = WeightLatency * share(item.LatencyNS, totalLatency)
		hotspot.FrequencyScore = WeightFrequency * share(float64(item.Executions), totalExecutions)
		hotspot.ChangeScore = WeightChange * recency(item.LastChange, opts.Now)
		hotspot.Score = round1(hotspot.ErrorScore + hotspot.LatencyScore + hotspot.FrequencyScore + hotspot.ChangeScore)
		hotspot.Grade = grade(hotspot.Score)
		hotspot.Explanation = explainHotspot(hotspot, opts.Now)
		hotspots = append(hotspots, hotspot)
	}
	sort.SliceStable(hotspots, func(i, j int) bool {
		if hotspots[i].Score != hotspots[j].Score {
			return hotspots[i].Score > hotspots[j].Score
		}
		if hotspots[i].File != hotspots[j].File {
			return hotspots[i].File < hotspots[j].File
		}
		return hotspots[i].Line < hotspots[j].Line
	})
	return hotspots
}

func share(part, total float64) float64 {
	if total <= 0 {
		return 0
	}
	value := part / total
	if value > 1 {
		return 1
	}
	if value < 0 {
		return 0
	}
	return value
}

// recency decays a change's contribution by half every ChangeHalfLife. A
// change in the future — a clock skew between the build host and here — scores
// as if it were now rather than off the top of the scale.
func recency(changed, now time.Time) float64 {
	if changed.IsZero() {
		return 0
	}
	age := now.Sub(changed)
	if age <= 0 {
		return 1
	}
	return math.Pow(0.5, age.Seconds()/ChangeHalfLife.Seconds())
}

// Grade is the exported form, so a store reading scores back can restore the
// traffic light without recomputing the whole hotspot.
func Grade(score float64) string { return grade(score) }

func grade(score float64) string {
	switch {
	case score >= 70:
		return "🔥"
	case score >= 40:
		return "🟡"
	default:
		return "🟢"
	}
}

func explainHotspot(hotspot Hotspot, now time.Time) string {
	parts := []string{}
	if hotspot.ErrorScore > 0 {
		parts = append(parts, fmt.Sprintf("%d of the window's errors", hotspot.Errors))
	}
	if hotspot.LatencyScore >= 1 {
		parts = append(parts, fmt.Sprintf("%.0f%% of the measured latency", 100*hotspot.LatencyScore/WeightLatency))
	}
	if hotspot.FrequencyScore >= 1 {
		parts = append(parts, fmt.Sprintf("%d executions", hotspot.Executions))
	}
	if hotspot.ChangeScore >= 1 {
		days := int(now.Sub(hotspot.LastChange).Hours() / 24)
		parts = append(parts, fmt.Sprintf("changed %d days ago", days))
	}
	if len(parts) == 0 {
		return "no runtime activity in the window"
	}
	out := parts[0]
	for _, part := range parts[1:] {
		out += ", " + part
	}
	return out
}

func round1(value float64) float64 { return math.Round(value*10) / 10 }
