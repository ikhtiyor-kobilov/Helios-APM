package alerting_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/alerting"
	"github.com/helios-io/helios/internal/model"
)

// fakeLogs counts every line it was asked about as `count`, and remembers the
// filter so a test can check what the rule actually searched for.
type fakeLogs struct {
	count  uint64
	err    error
	filter model.LogFilter
	step   time.Duration
}

func (f *fakeLogs) LogVolume(_ context.Context, filter model.LogFilter, step time.Duration) (model.LogVolume, error) {
	f.filter, f.step = filter, step
	if f.err != nil {
		return model.LogVolume{}, f.err
	}
	// Split across two buckets: the runner must add them up, not read one.
	return model.LogVolume{Points: []model.LogVolumePoint{
		{Total: f.count / 2}, {Total: f.count - f.count/2},
	}}, nil
}

func oomRule() alerting.Rule {
	return alerting.Rule{
		ID: 9, Name: "checkout runs out of memory", Kind: alerting.KindLogMatch, Service: "checkout",
		Environment: "production", Severity: alerting.SeverityCritical, Enabled: true,
		ChannelIDs: []int64{1},
		Definition: alerting.Definition{
			Search: "OutOfMemory", Level: "error", Threshold: 3,
			Attributes: map[string]string{"pod": "checkout-7"},
		},
	}
}

func TestLogMatchFiresWhenMoreLinesMatchThanAllowed(t *testing.T) {
	rule := oomRule()
	now := time.Now()

	quiet := rule.Evaluate(alerting.Sample{Value: 3}, now)
	if quiet.Err != nil || quiet.Firing {
		t.Fatalf("3 lines against a threshold of 3: %+v, want not firing", quiet)
	}
	loud := rule.Evaluate(alerting.Sample{Value: 4}, now)
	if !loud.Firing {
		t.Fatalf("4 lines against a threshold of 3: %+v, want firing", loud)
	}
	if !strings.Contains(loud.Summary, "4 log lines") || !strings.Contains(loud.Summary, "OutOfMemory") {
		t.Errorf("summary = %q, want the count and what was searched for", loud.Summary)
	}
}

func TestLogMatchBelowFiresWhenAnExpectedLineStops(t *testing.T) {
	rule := oomRule()
	rule.Definition.Comparator = alerting.Below
	rule.Definition.Threshold = 1

	// Zero matching lines is a measurement, not missing data: "the nightly
	// job did not log its success" is exactly the case this exists for.
	if breach := rule.Evaluate(alerting.Sample{Value: 0}, time.Now()); !breach.Firing {
		t.Fatalf("0 lines, below 1: %+v, want firing", breach)
	}
}

func TestLogMatchWithNothingToMatchIsBroken(t *testing.T) {
	rule := oomRule()
	rule.Definition = alerting.Definition{Threshold: 1}

	if breach := rule.Evaluate(alerting.Sample{Value: 5}, time.Now()); breach.Err == nil {
		t.Fatalf("a log rule with no search, level or attribute: %+v, want an error", breach)
	}
}

func TestRunnerCountsMatchingLogLinesOverTheWindow(t *testing.T) {
	logs := &fakeLogs{count: 7}
	h := newHarness(t, []alerting.Rule{oomRule()}, func(o *alerting.RunnerOptions) { o.Logs = logs })

	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}

	f := logs.filter
	if f.Service != "checkout" || f.Environment != "production" || f.Search != "OutOfMemory" ||
		f.MinSeverity != model.SeverityError || f.Attributes["pod"] != "checkout-7" {
		t.Errorf("filter = %+v, want the rule's service, environment, search, level and attribute", f)
	}
	if got := f.Range.To.Sub(f.Range.From); got != 5*time.Minute || logs.step != got {
		t.Errorf("window %s, step %s: want one five-minute bucket", got, logs.step)
	}
	messages := h.sender.all()
	if len(messages) != 1 || !strings.Contains(messages[0].Body, "in the last 5m: 7.\nLimit: 3\n") {
		t.Fatalf("messages = %+v, want one saying 7 lines matched", messages)
	}
}

func TestRunnerSkipsALogRuleItCannotCount(t *testing.T) {
	logs := &fakeLogs{err: errors.New("clickhouse is down")}
	h := newHarness(t, []alerting.Rule{oomRule()}, func(o *alerting.RunnerOptions) { o.Logs = logs })

	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	// A failed read is not zero lines: with a Below rule it would page.
	if got := len(h.sender.all()); got != 0 {
		t.Errorf("%d messages from a log read that failed, want none", got)
	}
}
