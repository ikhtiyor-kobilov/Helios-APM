package causal

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// Which node, which request.
//
// A root cause names a service; the person fixing it next asks which of its
// pods and which of its endpoints. Both answers are comparisons the stores
// already make — instances against each other, transactions against their own
// history (model.GradeTransaction) — so this only picks the ones that differ
// and says how.

const (
	// A node is slow when its p95 is twice its peers' median and the gap is
	// worth a sentence: 2ms against 1ms is twice and nothing.
	instanceSlowRatio     = 2.0
	instanceSlowCritical  = 4.0
	instanceSlowMinGapNS  = uint64(50 * time.Millisecond)
	instanceFailFloor     = 0.05
	instanceFailRatio     = 3.0
	instanceFailCritical  = 0.10
	instanceCPUSaturation = 0.85

	maxInstanceHotspots    = 2
	maxTransactionHotspots = 3
)

// Hotspots returns the nodes and requests of one service that stand out,
// worst first, nodes before requests.
func Hotspots(service string, instances []model.ServiceInstance, transactions []model.BusinessTransaction) []model.Hotspot {
	out := instanceHotspots(service, instances)
	return append(out, transactionHotspots(service, transactions)...)
}

func instanceHotspots(service string, instances []model.ServiceInstance) []model.Hotspot {
	graded := make([]model.ServiceInstance, 0, len(instances))
	for _, in := range instances {
		if in.Calls >= model.MinGradedCalls {
			graded = append(graded, in)
		}
	}
	if len(graded) < 2 {
		return nil
	}

	var out []model.Hotspot
	for i, in := range graded {
		var p95s []float64
		var calls, errors uint64
		for j, peer := range graded {
			if j == i {
				continue
			}
			p95s = append(p95s, float64(peer.Latency.P95))
			calls += peer.Calls
			errors += peer.Errors
		}
		peerP95 := uint64(median(p95s))
		peerErr := float64(errors) / float64(calls)

		slow := peerP95 > 0 && float64(in.Latency.P95) >= instanceSlowRatio*float64(peerP95) &&
			in.Latency.P95-peerP95 >= instanceSlowMinGapNS
		failing := in.ErrorRate >= instanceFailFloor && in.ErrorRate >= instanceFailRatio*peerErr
		if !slow && !failing {
			continue
		}

		h := model.Hotspot{
			Kind: model.HotspotInstance, Service: service, Name: in.ID, Level: model.TransactionWarning,
			Calls: in.Calls, ErrorRate: in.ErrorRate, P95NS: in.Latency.P95,
			ReferenceP95NS: peerP95, ReferenceErrorRate: peerErr,
		}
		if (slow && float64(in.Latency.P95) >= instanceSlowCritical*float64(peerP95)) ||
			(failing && in.ErrorRate >= instanceFailCritical) {
			h.Level = model.TransactionCritical
		}
		if in.Resources != nil {
			h.CPUPeak = in.Resources.CPUPeak
		}

		var english []string
		var parts []*model.Phrase
		if slow {
			ratio := math.Round(float64(in.Latency.P95)/float64(peerP95)*10) / 10
			english = append(english, fmt.Sprintf("p95 %s against %s on its %d peers (%.1f×)",
				formatNS(in.Latency.P95), formatNS(peerP95), len(graded)-1, ratio))
			parts = append(parts, model.Say("say.hotspot.instance.slow",
				"p95_ns", in.Latency.P95, "peer_ns", peerP95, "peers", len(graded)-1, "ratio_x", ratio))
		}
		if failing {
			english = append(english, fmt.Sprintf("%.1f%% of calls failing against %.1f%% on its peers",
				in.ErrorRate*100, peerErr*100))
			parts = append(parts, model.Say("say.hotspot.instance.failing",
				"rate_ratio", in.ErrorRate, "peer_ratio", peerErr))
		}
		if h.CPUPeak >= instanceCPUSaturation {
			english = append(english, fmt.Sprintf("its CPU peaked at %.0f%%", h.CPUPeak*100))
			parts = append(parts, model.Say("say.hotspot.instance.cpu", "cpu_ratio", h.CPUPeak))
		}
		h.Summary = fmt.Sprintf("node %s of %s stands out: %s", in.ID, service, strings.Join(english, "; "))
		h.SummaryPhrase = model.Say("say.hotspot.instance", "name", in.ID, "service", service, "details", parts)
		out = append(out, h)
	}

	sortHotspots(out)
	if len(out) > maxInstanceHotspots {
		out = out[:maxInstanceHotspots]
	}
	return out
}

func transactionHotspots(service string, transactions []model.BusinessTransaction) []model.Hotspot {
	var out []model.Hotspot
	for _, tx := range transactions {
		if tx.Status == nil || (tx.Status.Level != model.TransactionWarning && tx.Status.Level != model.TransactionCritical) {
			continue
		}
		h := model.Hotspot{
			Kind: model.HotspotTransaction, Service: tx.Service, Name: tx.Name, Level: tx.Status.Level,
			Calls: tx.Calls, ErrorRate: tx.ErrorRate, P95NS: tx.Latency.P95, Reasons: tx.Status.Reasons,
		}
		if tx.Previous != nil {
			h.ReferenceP95NS = tx.Previous.Latency.P95
			h.ReferenceErrorRate = tx.Previous.ErrorRate
		}
		var baseline uint64
		if tx.Health != nil {
			baseline = tx.Health.BaselineNs
		}

		var english []string
		var parts []*model.Phrase
		for _, r := range tx.Status.Reasons {
			switch r.Code {
			case model.ReasonErrors:
				english = append(english, fmt.Sprintf("%.1f%% of calls fail", r.Value*100))
				parts = append(parts, model.Say("say.hotspot.tx.errors", "rate_ratio", r.Value))
			case model.ReasonSlowCalls:
				english = append(english, fmt.Sprintf("%.0f%% of calls are slow for it (usual %s)", r.Value*100, formatNS(baseline)))
				parts = append(parts, model.Say("say.hotspot.tx.slow", "share_ratio", r.Value, "baseline_ns", baseline))
			case model.ReasonStalledCalls:
				english = append(english, fmt.Sprintf("%.0f%% of calls stall (usual %s)", r.Value*100, formatNS(baseline)))
				parts = append(parts, model.Say("say.hotspot.tx.stalled", "share_ratio", r.Value, "baseline_ns", baseline))
			case model.ReasonLatencyRegression:
				english = append(english, fmt.Sprintf("p95 %s → %s against the window before",
					formatNS(h.ReferenceP95NS), formatNS(h.P95NS)))
				parts = append(parts, model.Say("say.hotspot.tx.latency",
					"from_ns", h.ReferenceP95NS, "to_ns", h.P95NS, "ratio_x", math.Round(r.Value*10)/10))
			case model.ReasonErrorRegression:
				english = append(english, fmt.Sprintf("errors %.1f%% → %.1f%% against the window before",
					h.ReferenceErrorRate*100, h.ErrorRate*100))
				parts = append(parts, model.Say("say.hotspot.tx.errorRegression",
					"from_ratio", h.ReferenceErrorRate, "to_ratio", h.ErrorRate))
			}
		}
		h.Summary = fmt.Sprintf("request %s on %s: %s", tx.Name, tx.Service, strings.Join(english, "; "))
		h.SummaryPhrase = model.Say("say.hotspot.tx", "name", tx.Name, "service", tx.Service, "details", parts)
		out = append(out, h)
	}

	sortHotspots(out)
	if len(out) > maxTransactionHotspots {
		out = out[:maxTransactionHotspots]
	}
	return out
}

// sortHotspots puts critical first, then the busier: a bad endpoint taking a
// thousand calls a minute is the one to fix before a bad one taking ten.
func sortHotspots(h []model.Hotspot) {
	sort.SliceStable(h, func(i, j int) bool {
		if (h[i].Level == model.TransactionCritical) != (h[j].Level == model.TransactionCritical) {
			return h[i].Level == model.TransactionCritical
		}
		return h[i].Calls > h[j].Calls
	})
}
