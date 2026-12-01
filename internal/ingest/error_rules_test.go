package ingest_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/ingest"
	"github.com/helios-io/helios/internal/model"
)

type capture struct {
	mu    sync.Mutex
	spans []model.Span
}

func (c *capture) Push(spans []model.Span) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.spans = append(c.spans, spans...)
	return nil
}

type ruleSource struct {
	mu    sync.Mutex
	rules []model.ErrorRule
	err   error
	reads int
}

func (s *ruleSource) ErrorRules(context.Context) ([]model.ErrorRule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reads++
	return s.rules, s.err
}

func (s *ruleSource) set(rules []model.ErrorRule, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rules, s.err = rules, err
}

func notFound() model.Span {
	return model.Span{ServiceName: "checkout", StatusCode: model.StatusError, HTTPStatusCode: 404}
}

func TestErrorRuleFilter_ReclassifiesBeforeTheNextStage(t *testing.T) {
	next := &capture{}
	source := &ruleSource{rules: []model.ErrorRule{{ID: 4, Kind: model.ErrorRuleHTTPStatus, Match: "404"}}}
	filter := ingest.NewErrorRuleFilter(ingest.ErrorRuleFilterOptions{Next: next, Source: source})

	if err := filter.Refresh(context.Background()); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if err := filter.Push([]model.Span{notFound()}); err != nil {
		t.Fatalf("push: %v", err)
	}
	if len(next.spans) != 1 || next.spans[0].IsError() {
		t.Fatalf("the next stage saw %+v", next.spans)
	}
	if got := next.spans[0].Attributes[model.ErrorRuleAttribute]; got != "4" {
		t.Fatalf("mark = %q", got)
	}
}

func TestErrorRuleFilter_KeepsTheLastRulesWhenTheStoreFails(t *testing.T) {
	next := &capture{}
	source := &ruleSource{rules: []model.ErrorRule{{ID: 4, Kind: model.ErrorRuleHTTPStatus, Match: "404"}}}
	filter := ingest.NewErrorRuleFilter(ingest.ErrorRuleFilterOptions{Next: next, Source: source})
	_ = filter.Refresh(context.Background())

	// The control plane going away must not turn every 404 back into an
	// error: the rules that were in force stay in force until it answers.
	source.set(nil, errors.New("postgres is down"))
	if err := filter.Refresh(context.Background()); err == nil {
		t.Fatal("a failed read reported success")
	}
	_ = filter.Push([]model.Span{notFound()})
	if next.spans[0].IsError() {
		t.Fatal("a failed refresh dropped the rules")
	}

	// A successful read of no rules is a real answer, and is obeyed.
	source.set([]model.ErrorRule{}, nil)
	_ = filter.Refresh(context.Background())
	_ = filter.Push([]model.Span{notFound()})
	if !next.spans[1].IsError() {
		t.Fatal("deleted rules stayed in force")
	}
}

func TestErrorRuleFilter_RunRefreshesUntilStopped(t *testing.T) {
	source := &ruleSource{}
	filter := ingest.NewErrorRuleFilter(ingest.ErrorRuleFilterOptions{
		Next: &capture{}, Source: source, Interval: 5 * time.Millisecond,
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { filter.Run(ctx); close(done) }()

	deadline := time.Now().Add(2 * time.Second)
	for {
		source.mu.Lock()
		reads := source.reads
		source.mu.Unlock()
		if reads >= 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("only %d reads", reads)
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-done
}

// a classic APM's HTTP error detection runs before the rules: a server 404 the
// SDK left unset reaches the next stage as an error, and a 500 a rule has not
// touched stays one.
func TestErrorRuleFilter_CountsServerStatusesBeforeTheRules(t *testing.T) {
	next := &capture{}
	filter := ingest.NewErrorRuleFilter(ingest.ErrorRuleFilterOptions{
		Next: next, Source: &ruleSource{}, HTTPErrors: model.DefaultHTTPErrorRange,
	})
	if err := filter.Push([]model.Span{{Kind: model.KindServer, HTTPStatusCode: 404}}); err != nil {
		t.Fatalf("push: %v", err)
	}
	if len(next.spans) != 1 || !next.spans[0].IsError() || next.spans[0].Attributes[model.ErrorDetectedAttribute] != "http_status" {
		t.Fatalf("the next stage saw %+v, want the 404 as an error", next.spans)
	}
}
