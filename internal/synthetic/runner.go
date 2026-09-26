package synthetic

import (
	"context"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// Store is where checks and their last results live.
type Store interface {
	Checks(ctx context.Context) ([]Check, error)
	RecordResult(ctx context.Context, id int64, r Result) error
}

// SpanWriter is where the runs go to be read like any other request.
type SpanWriter interface {
	WriteSpans(ctx context.Context, spans []model.Span) error
}

// Lock is the same leader election the alert evaluator uses: two API replicas
// must not both probe, or every check runs twice and every error rate halves.
type Lock interface {
	Acquire(ctx context.Context) (bool, error)
	Release(ctx context.Context) error
}

// RunnerOptions configures a Runner.
type RunnerOptions struct {
	Store  Store
	Spans  SpanWriter
	Lock   Lock
	Client *http.Client
	Logger *slog.Logger
	// Tick is how often due checks are looked for. The interval of a check
	// is honoured to within one tick.
	Tick time.Duration
	// Concurrency bounds how many checks run at once.
	Concurrency int
	Now         func() time.Time
}

// Runner runs every due check on each tick.
type Runner struct {
	opts    RunnerOptions
	running sync.Map // check id → struct{}: a slow check is not started twice
}

func NewRunner(opts RunnerOptions) *Runner {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Tick <= 0 {
		opts.Tick = 5 * time.Second
	}
	if opts.Concurrency <= 0 {
		opts.Concurrency = 8
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Client == nil {
		opts.Client = &http.Client{
			// Redirects are followed a few times, as a browser would; a
			// loop is a failure, not a hang.
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 5 {
					return http.ErrUseLastResponse
				}
				return nil
			},
		}
	}
	return &Runner{opts: opts}
}

// Run loops until ctx ends.
func (r *Runner) Run(ctx context.Context) {
	ticker := time.NewTicker(r.opts.Tick)
	defer ticker.Stop()
	defer func() {
		if r.opts.Lock != nil {
			_ = r.opts.Lock.Release(context.Background())
		}
	}()

	held := false
	for {
		if r.opts.Lock != nil {
			ok, err := r.opts.Lock.Acquire(ctx)
			if err != nil {
				r.opts.Logger.Warn("synthetic runner lock", "error", err)
			}
			if ok != held {
				held = ok
				if held {
					r.opts.Logger.Info("this process now runs the synthetic checks")
				}
			}
		} else {
			held = true
		}
		if held {
			r.Tick(ctx)
		}

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Tick starts every due check and waits for them. It is exported for tests,
// which drive the runner one tick at a time.
func (r *Runner) Tick(ctx context.Context) {
	checks, err := r.opts.Store.Checks(ctx)
	if err != nil {
		r.opts.Logger.Warn("could not read the synthetic checks", "error", err)
		return
	}
	now := r.opts.Now()

	sem := make(chan struct{}, r.opts.Concurrency)
	var wg sync.WaitGroup
	for _, check := range checks {
		if !check.Due(now) {
			continue
		}
		if _, busy := r.running.LoadOrStore(check.ID, struct{}{}); busy {
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(c Check) {
			defer wg.Done()
			defer func() { <-sem }()
			defer r.running.Delete(c.ID)
			r.RunOne(ctx, c)
		}(check)
	}
	wg.Wait()
}

// RunOne probes one check, writes its span and records its result.
func (r *Runner) RunOne(ctx context.Context, c Check) Result {
	result := Probe(ctx, r.opts.Client, c, r.opts.Now)
	if r.opts.Spans != nil {
		if err := r.opts.Spans.WriteSpans(ctx, []model.Span{Span(c, result)}); err != nil {
			r.opts.Logger.Warn("could not write a synthetic span", "check", c.ID, "error", err)
		}
	}
	if err := r.opts.Store.RecordResult(ctx, c.ID, result); err != nil {
		r.opts.Logger.Warn("could not record a synthetic result", "check", c.ID, "error", err)
	}
	return result
}
