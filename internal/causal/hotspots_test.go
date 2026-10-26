package causal

import (
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

func instance(id string, calls, errors uint64, p95 time.Duration) model.ServiceInstance {
	rate := 0.0
	if calls > 0 {
		rate = float64(errors) / float64(calls)
	}
	return model.ServiceInstance{ID: id, RED: model.RED{
		Calls: calls, Errors: errors, ErrorRate: rate, Latency: model.Quantiles{P95: uint64(p95)},
	}}
}

func TestHotspotsNamesTheOneSlowInstance(t *testing.T) {
	got := Hotspots("checkout", []model.ServiceInstance{
		instance("pod-a", 500, 0, 80*time.Millisecond),
		instance("pod-b", 500, 0, 90*time.Millisecond),
		instance("pod-c", 500, 0, 900*time.Millisecond),
	}, nil)
	if len(got) != 1 {
		t.Fatalf("want one hotspot, got %+v", got)
	}
	h := got[0]
	if h.Kind != model.HotspotInstance || h.Name != "pod-c" || h.Level != model.TransactionCritical {
		t.Fatalf("wrong hotspot: %+v", h)
	}
	// median() is nearest-rank: of two peers, the lower.
	if h.ReferenceP95NS != uint64(80*time.Millisecond) {
		t.Fatalf("peer p95 should be the median of the others, got %d", h.ReferenceP95NS)
	}
	if !strings.Contains(h.Summary, "pod-c") || h.SummaryPhrase == nil {
		t.Fatalf("summary not written: %+v", h)
	}
}

func TestHotspotsIgnoresEvenlySlowAndQuietInstances(t *testing.T) {
	// Slow together is the service, not a node; a pod with three calls is
	// noise; and a 2ms vs 1ms gap is not worth a sentence.
	got := Hotspots("checkout", []model.ServiceInstance{
		instance("pod-a", 500, 0, 900*time.Millisecond),
		instance("pod-b", 500, 0, 950*time.Millisecond),
		instance("pod-c", 3, 3, 9*time.Second),
	}, nil)
	for _, h := range got {
		if h.Kind == model.HotspotInstance {
			t.Fatalf("no instance should stand out, got %+v", h)
		}
	}
	if got := Hotspots("checkout", []model.ServiceInstance{
		instance("pod-a", 500, 0, time.Millisecond), instance("pod-b", 500, 0, 3*time.Millisecond),
	}, nil); len(got) != 0 {
		t.Fatalf("a 2ms gap is not worth a sentence, got %+v", got)
	}
	if got := Hotspots("checkout", []model.ServiceInstance{instance("only", 500, 400, time.Second)}, nil); len(got) != 0 {
		t.Fatalf("one instance has no peers to differ from, got %+v", got)
	}
}

func TestHotspotsNamesTheFailingInstance(t *testing.T) {
	got := Hotspots("checkout", []model.ServiceInstance{
		instance("pod-a", 1000, 2, 80*time.Millisecond),
		instance("pod-b", 1000, 300, 80*time.Millisecond),
	}, nil)
	if len(got) != 1 || got[0].Name != "pod-b" || got[0].ErrorRate != 0.3 {
		t.Fatalf("want pod-b failing, got %+v", got)
	}
}

func TestHotspotsRanksGradedTransactions(t *testing.T) {
	txs := []model.BusinessTransaction{
		{Service: "checkout", Name: "GET /health", RED: model.RED{Calls: 900},
			Status: &model.TransactionStatus{Level: model.TransactionNormal}},
		{Service: "checkout", Name: "POST /pay", RED: model.RED{Calls: 200, ErrorRate: 0.2, Latency: model.Quantiles{P95: uint64(2 * time.Second)}},
			Previous: &model.RED{Calls: 200, Latency: model.Quantiles{P95: uint64(200 * time.Millisecond)}},
			Status: &model.TransactionStatus{Level: model.TransactionCritical, Reasons: []model.TransactionReason{
				{Code: model.ReasonErrors, Level: model.TransactionCritical, Value: 0.2},
				{Code: model.ReasonLatencyRegression, Level: model.TransactionCritical, Value: 10},
			}}},
		{Service: "checkout", Name: "GET /cart", RED: model.RED{Calls: 300},
			Health: &model.TransactionHealth{BaselineNs: uint64(50 * time.Millisecond)},
			Status: &model.TransactionStatus{Level: model.TransactionWarning, Reasons: []model.TransactionReason{
				{Code: model.ReasonSlowCalls, Level: model.TransactionWarning, Value: 0.15},
			}}},
	}
	got := Hotspots("checkout", nil, txs)
	if len(got) != 2 || got[0].Name != "POST /pay" || got[1].Name != "GET /cart" {
		t.Fatalf("want the critical then the warning transaction, got %+v", got)
	}
	parts, _ := got[0].SummaryPhrase.Args["details"].([]*model.Phrase)
	if len(parts) != 2 || parts[1].Key != "say.hotspot.tx.latency" {
		t.Fatalf("each reason should become a phrase, got %+v", got[0].SummaryPhrase)
	}
	if !strings.Contains(got[0].Summary, "200ms → 2.00s") {
		t.Fatalf("english summary should carry the regression, got %q", got[0].Summary)
	}
}
