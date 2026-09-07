package code

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"
)

// The indexing queue.
//
// Indexing used to happen on whichever goroutine asked for it, which for the
// only caller meant an HTTP request: a POST that parses a monorepo blocks for
// minutes, times out in the middle, and leaves nobody knowing whether the run
// finished. It also meant an estate could not bound how much of the box its
// indexing was allowed to take.
//
// The queue is the seam. Today it is goroutines in this process; a hundred
// repositories on more than one node replaces Pool with an implementation that
// hands the same IndexJob to a worker elsewhere, and nothing above the Queue
// interface changes.

// IndexJob is one repository to index.
type IndexJob struct {
	RepositoryID int64 `json:"repository_id"`
	// Full forces a complete reparse rather than the diff since the indexed
	// commit. It is the repair path for an index somebody has reason to
	// distrust.
	Full bool `json:"full"`
}

// Queue is where an indexing run is handed off to.
type Queue interface {
	Submit(job IndexJob) error
}

var (
	// ErrQueueFull is returned when the queue is at its depth. Rejecting is
	// the point: a queue that grew without bound would turn one stuck indexer
	// into an out-of-memory kill.
	ErrQueueFull = errors.New("the indexing queue is full")
	// ErrAlreadyQueued is returned when the repository is already waiting or
	// running. Indexing one working tree twice at once wastes parse throughput
	// and races two writers applying two indexes of the same commit.
	ErrAlreadyQueued = errors.New("this repository is already being indexed")
	// ErrNoQueue is returned by a service asked to queue work with no queue
	// attached. The caller is told rather than silently given a synchronous
	// run it did not ask for.
	ErrNoQueue = errors.New("no indexing queue is configured")
)

// PoolOptions configures a Pool.
type PoolOptions struct {
	// Run is the work itself, normally Service.Index.
	Run func(ctx context.Context, job IndexJob) error
	// Workers is how many repositories are indexed at once. Default 1: each
	// run already parses its own files in parallel, and two full runs at once
	// on a shared box is how indexing starves the API it lives beside.
	Workers int
	// Depth is how many jobs may wait. Default 32.
	Depth int
	// Timeout bounds one run. Default an hour: a monorepo is minutes, and an
	// indexer that has been going for an hour is stuck rather than thorough.
	Timeout time.Duration
	Logger  *slog.Logger
}

// Pool is the in-process implementation of Queue.
type Pool struct {
	run     func(ctx context.Context, job IndexJob) error
	jobs    chan IndexJob
	workers int
	timeout time.Duration
	logger  *slog.Logger

	mu       sync.Mutex
	inFlight map[int64]bool

	start sync.Once
	stop  sync.Once
	wg    sync.WaitGroup
}

// NewPool builds a pool. It does not start it.
func NewPool(opts PoolOptions) (*Pool, error) {
	if opts.Run == nil {
		return nil, errors.New("code: an indexing pool needs something to run")
	}
	if opts.Workers <= 0 {
		opts.Workers = 1
	}
	if opts.Depth <= 0 {
		opts.Depth = 32
	}
	if opts.Timeout <= 0 {
		opts.Timeout = time.Hour
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	return &Pool{
		run: opts.Run, jobs: make(chan IndexJob, opts.Depth),
		workers: opts.Workers, timeout: opts.Timeout, logger: opts.Logger,
		inFlight: map[int64]bool{},
	}, nil
}

// Start launches the workers. Cancelling ctx stops them after the job each is
// on, which is the same contract every other background loop in this codebase
// has.
func (p *Pool) Start(ctx context.Context) {
	p.start.Do(func() {
		for i := 0; i < p.workers; i++ {
			p.wg.Add(1)
			go p.worker(ctx)
		}
	})
}

func (p *Pool) worker(ctx context.Context) {
	defer p.wg.Done()
	for {
		select {
		case <-ctx.Done():
			return
		case job, ok := <-p.jobs:
			if !ok {
				return
			}
			p.execute(ctx, job)
		}
	}
}

func (p *Pool) execute(ctx context.Context, job IndexJob) {
	// The job outlives the request that asked for it, so it is bounded by its
	// own timeout rather than by a caller that has long since gone away.
	runCtx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	defer p.release(job.RepositoryID)

	started := time.Now()
	if err := p.run(runCtx, job); err != nil {
		// The failure is already recorded against the repository by the run
		// itself; this is the operator's copy, because a queued job that fails
		// has no response to fail into.
		p.logger.Error("indexing run failed",
			"repository", job.RepositoryID, "full", job.Full, "error", err)
		return
	}
	p.logger.Info("indexing run finished",
		"repository", job.RepositoryID, "full", job.Full, "duration", time.Since(started))
}

// Submit queues a repository.
func (p *Pool) Submit(job IndexJob) error {
	p.mu.Lock()
	if p.inFlight[job.RepositoryID] {
		p.mu.Unlock()
		return ErrAlreadyQueued
	}
	p.inFlight[job.RepositoryID] = true
	p.mu.Unlock()

	select {
	case p.jobs <- job:
		return nil
	default:
		p.release(job.RepositoryID)
		return ErrQueueFull
	}
}

func (p *Pool) release(repositoryID int64) {
	p.mu.Lock()
	delete(p.inFlight, repositoryID)
	p.mu.Unlock()
}

// Pending is how many jobs are waiting or running. It is what a status
// endpoint reports and what a test waits on.
func (p *Pool) Pending() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.inFlight)
}

// Close stops accepting work and waits for what is running.
func (p *Pool) Close() {
	p.stop.Do(func() { close(p.jobs) })
	p.wg.Wait()
}
