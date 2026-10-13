package alerting_test

import (
	"context"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/alerting"
	"github.com/helios-io/helios/internal/model"
)

type batchSeries struct {
	fakeSeries
	batches, singles int
	asked            []string
}

func (b *batchSeries) RED(ctx context.Context, f model.REDFilter) (model.REDSeries, error) {
	b.singles++
	return b.fakeSeries.RED(ctx, f)
}

func (b *batchSeries) REDPerService(_ context.Context, f model.REDFilter) (map[string]model.REDSeries, error) {
	b.batches++
	b.asked = append(b.asked, f.AllowedServices...)
	out := map[string]model.REDSeries{}
	for _, s := range f.AllowedServices {
		out[s] = model.REDSeries{Service: s}
	}
	return out, nil
}

func TestBaselines_OneReadPerStepForEveryDeviationRule(t *testing.T) {
	deviation := func(id int64, service string, metric alerting.Metric) alerting.Rule {
		return alerting.Rule{
			ID: id, Name: service, Kind: alerting.KindBaselineDeviation, Service: service,
			Environment: "production", Severity: alerting.SeverityWarning, Enabled: true,
			Definition: alerting.Definition{Metric: metric, Sigma: 3},
		}
	}
	// Default protection's shape: several deviation rules per service.
	rules := []alerting.Rule{
		deviation(1, "checkout", alerting.MetricLatencyP99),
		deviation(2, "checkout", alerting.MetricErrorRate),
		deviation(3, "payment", alerting.MetricLatencyP99),
	}
	series := &batchSeries{}
	h := newHarness(t, rules, func(o *alerting.RunnerOptions) { o.Series = series })
	series.services = []model.ServiceSummary{
		serviceAt("checkout", time.Millisecond, 100, *h.clock),
		serviceAt("payment", time.Millisecond, 100, *h.clock),
	}

	for i := 0; i < 3; i++ { // three ticks inside one five-minute step
		if err := h.runner.Tick(context.Background()); err != nil {
			t.Fatal(err)
		}
		*h.clock = h.clock.Add(30 * time.Second)
	}
	if series.batches != 1 || series.singles != 0 || len(series.asked) != 2 {
		t.Fatalf("batches=%d singles=%d asked=%v; want one batch of both services and no per-rule reads",
			series.batches, series.singles, series.asked)
	}

	*h.clock = h.clock.Add(5 * time.Minute) // the newest point has closed
	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if series.batches != 2 {
		t.Fatalf("a new baseline step must read again, batches=%d", series.batches)
	}
}
