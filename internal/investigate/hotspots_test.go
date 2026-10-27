package investigate

import (
	"context"
	"errors"
	"testing"

	"github.com/helios-io/helios/internal/model"
)

// recordingHotspots records the transaction filter the engine asked with.
type recordingHotspots struct {
	filter model.TransactionFilter
	asked  bool
}

func (r *recordingHotspots) Instances(context.Context, model.InstanceFilter) ([]model.ServiceInstance, error) {
	return nil, nil
}

func (r *recordingHotspots) Transactions(_ context.Context, f model.TransactionFilter) ([]model.BusinessTransaction, error) {
	r.filter, r.asked = f, true
	return nil, nil
}

type fixedRules struct {
	rules      []model.TransactionRule
	thresholds []model.TransactionThresholds
	err        error
}

func (f fixedRules) TransactionRules(context.Context) ([]model.TransactionRule, error) {
	return f.rules, f.err
}

func (f fixedRules) TransactionThresholds(context.Context) ([]model.TransactionThresholds, error) {
	return f.thresholds, nil
}

// The hotspots read requests the way the transaction list does: without what
// the operators excluded, by their static thresholds.
func TestServiceHotspots_ApplyTheOperatorsRules(t *testing.T) {
	hotspots := &recordingHotspots{}
	health := model.TransactionRule{Service: "checkout", Pattern: "GET /health"}
	limit := model.TransactionThresholds{Service: "checkout", Name: "POST /pay"}
	engine := newEngine(t, cascadeStore(), func(o *Options) {
		o.Hotspots = hotspots
		o.TransactionRules = fixedRules{rules: []model.TransactionRule{health}, thresholds: []model.TransactionThresholds{limit}}
	})

	engine.serviceHotspots(context.Background(), "checkout", "", model.TimeRange{From: origin, To: at(10)}, nil)

	if !hotspots.asked {
		t.Fatal("the requests were not read")
	}
	if len(hotspots.filter.Exclude) != 1 || hotspots.filter.Exclude[0].Pattern != "GET /health" {
		t.Errorf("Exclude = %+v, want the health check", hotspots.filter.Exclude)
	}
	if len(hotspots.filter.Thresholds) != 1 || hotspots.filter.Thresholds[0].Name != "POST /pay" {
		t.Errorf("Thresholds = %+v", hotspots.filter.Thresholds)
	}
}

// Rules that cannot be read leave the requests out, not in unfiltered.
func TestServiceHotspots_UnreadableRulesLeaveTheRequestsOut(t *testing.T) {
	hotspots := &recordingHotspots{}
	engine := newEngine(t, cascadeStore(), func(o *Options) {
		o.Hotspots = hotspots
		o.TransactionRules = fixedRules{err: errors.New("postgres: connection refused")}
	})

	engine.serviceHotspots(context.Background(), "checkout", "", model.TimeRange{From: origin, To: at(10)}, nil)

	if hotspots.asked {
		t.Error("requests were read without the rules that exclude the health checks")
	}
}
