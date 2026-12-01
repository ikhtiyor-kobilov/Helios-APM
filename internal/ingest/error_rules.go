package ingest

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/otlp"
)

// ErrorRuleSource is where the error detection rules are kept.
type ErrorRuleSource interface {
	ErrorRules(ctx context.Context) ([]model.ErrorRule, error)
}

// ErrorRuleFilterOptions configures an ErrorRuleFilter.
type ErrorRuleFilterOptions struct {
	Next   otlp.Consumer
	Source ErrorRuleSource
	// Interval is how often the rules are read again. A rule saved in the
	// console is in force within one interval; 30s by default.
	Interval time.Duration
	Logger   *slog.Logger
	// HTTPErrors is the server response statuses counted as errors before the
	// rules run, as a classic APM counts them; the zero value counts none.
	HTTPErrors model.HTTPErrorRange
}

// ErrorRuleFilter applies the error detection rules to spans as they arrive.
//
// It is a decorator around the next span consumer, in front of the tail
// sampler as well as the pipeline: a failure a rule says is not an error must
// not be kept by the sampler for being one, and the service graph, which reads
// the pipeline's output, must not draw its edge red. Applying the rules here
// once is what keeps those three agreeing with every rollup.
//
// The rules are read from the control plane on a timer, never per batch: the
// ingest path does not wait on Postgres. When a read fails the rules in force
// stay in force — a control-plane restart must not turn every expected 404
// back into an error, page somebody, and burn an objective in the meantime.
type ErrorRuleFilter struct {
	next       otlp.Consumer
	source     ErrorRuleSource
	interval   time.Duration
	logger     *slog.Logger
	httpErrors model.HTTPErrorRange
	rules      atomic.Pointer[model.ErrorRules]
}

func NewErrorRuleFilter(opts ErrorRuleFilterOptions) *ErrorRuleFilter {
	if opts.Interval <= 0 {
		opts.Interval = 30 * time.Second
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	f := &ErrorRuleFilter{next: opts.Next, source: opts.Source, interval: opts.Interval, logger: opts.Logger, httpErrors: opts.HTTPErrors}
	f.rules.Store(&model.ErrorRules{})
	return f
}

// Push counts the HTTP statuses that are errors, then reclassifies what the
// rules match, and hands the batch on. The order is a classic APM's: a status in
// the range is an error unless a rule says it is not.
func (f *ErrorRuleFilter) Push(spans []model.Span) error {
	f.httpErrors.Apply(spans)
	f.rules.Load().Apply(spans)
	return f.next.Push(spans)
}

// Refresh reads the rules once.
func (f *ErrorRuleFilter) Refresh(ctx context.Context) error {
	rules, err := f.source.ErrorRules(ctx)
	if err != nil {
		return err
	}
	compiled := model.CompileErrorRules(rules)
	f.rules.Store(&compiled)
	return nil
}

// Run refreshes the rules until ctx is done, starting with a read right away
// so a collector that has just started applies them from its first minute.
func (f *ErrorRuleFilter) Run(ctx context.Context) {
	ticker := time.NewTicker(f.interval)
	defer ticker.Stop()
	for {
		readCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		if err := f.Refresh(readCtx); err != nil && ctx.Err() == nil {
			f.logger.Warn("error detection rules not refreshed; the last ones read stay in force", "error", err)
		}
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
