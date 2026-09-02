package pipeline_test

import (
	"context"
	"errors"
	"testing"

	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/pipeline"
)

type recordingSink struct {
	name  string
	order *[]string
	err   error
}

func (r *recordingSink) WriteSpans(context.Context, []model.Span) error {
	*r.order = append(*r.order, r.name)
	return r.err
}

func TestTee_WritesToEverySinkInOrder(t *testing.T) {
	var order []string
	tee := pipeline.Tee(
		&recordingSink{name: "spans", order: &order},
		&recordingSink{name: "graph", order: &order},
	)

	if err := tee.WriteSpans(context.Background(), []model.Span{{}}); err != nil {
		t.Fatalf("WriteSpans: %v", err)
	}
	if len(order) != 2 || order[0] != "spans" || order[1] != "graph" {
		t.Errorf("call order = %v, want [spans graph]", order)
	}
}

// Order is a guarantee, not an accident: the derived sinks must only see spans
// that the primary store already accepted.
func TestTee_StopsAtTheFirstFailure(t *testing.T) {
	var order []string
	want := errors.New("primary sink failed")
	tee := pipeline.Tee(
		&recordingSink{name: "spans", order: &order, err: want},
		&recordingSink{name: "graph", order: &order},
	)

	err := tee.WriteSpans(context.Background(), []model.Span{{}})
	if !errors.Is(err, want) {
		t.Fatalf("WriteSpans error = %v, want %v", err, want)
	}
	if len(order) != 1 {
		t.Errorf("call order = %v, want only the first sink", order)
	}
}

func TestTee_WithOneSinkReturnsItUnwrapped(t *testing.T) {
	only := &recordingSink{name: "spans", order: new([]string)}
	if got := pipeline.Tee(only); got != pipeline.Sink(only) {
		t.Errorf("Tee of one sink = %v, want the sink itself", got)
	}
}
