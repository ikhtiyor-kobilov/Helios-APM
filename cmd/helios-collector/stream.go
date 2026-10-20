package main

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/helios-io/helios/internal/config"
	"github.com/helios-io/helios/internal/pipeline"
	"github.com/helios-io/helios/internal/telemetry"
)

// stream is one signal's pipeline: its own ring buffer, its own write-ahead log
// and its own batcher.
//
// One shared buffer across the three signals would make them compete for the
// same slots, and the loser would be whichever signal happened to be quiet: a
// service logging a megabyte a second would push out the spans an incident is
// being diagnosed from. Separate streams are also what lets a pillar be turned
// off without leaving a dead buffer and an empty WAL behind.
//
// Every stream shares the configured sizes. WALMaxBytes is therefore a limit
// per stream and not a total, which is deliberate: an operator sizing the WAL
// is answering "how long may a sink outage last", and that answer does not get
// shorter because a second signal is enabled.
type stream[T any] struct {
	kind    string
	wal     *pipeline.WAL[T]
	ingress *pipeline.Ingress[T]
	batcher *pipeline.Batcher[T]
	logger  *slog.Logger
}

type streamOptions[T any] struct {
	// Kind names the signal in log lines: "spans", "logs", "metrics".
	Kind   string
	Dir    string
	Config config.CollectorConfig
	Sink   pipeline.Sink[T]
	Logger *slog.Logger
}

func newStream[T any](opts streamOptions[T]) (*stream[T], error) {
	wal, err := pipeline.OpenWAL[T](pipeline.WALOptions{
		Dir:      opts.Dir,
		MaxBytes: opts.Config.WALMaxBytes,
	})
	if err != nil {
		return nil, fmt.Errorf("%s wal: %w", opts.Kind, err)
	}

	ingress, err := pipeline.NewIngress(pipeline.IngressOptions[T]{
		Capacity: opts.Config.RingBufferSize,
		WAL:      wal,
	})
	if err != nil {
		_ = wal.Close()
		return nil, fmt.Errorf("%s ingress: %w", opts.Kind, err)
	}

	return &stream[T]{
		kind:    opts.Kind,
		wal:     wal,
		ingress: ingress,
		batcher: pipeline.NewBatcher(pipeline.BatcherOptions[T]{
			Ingress:    ingress,
			Sink:       opts.Sink,
			Kind:       opts.Kind,
			MaxRecords: opts.Config.BatchMaxSpans,
			MaxDelay:   opts.Config.BatchMaxDelay,
			// A hung insert hands its batch to the WAL instead of holding it
			// in memory for the next SIGKILL to take.
			FlushTimeout: opts.Config.BatchFlushTimeout,
			Logger:       opts.Logger,
		}),
		logger: opts.Logger,
	}, nil
}

// run starts the batcher and the drain loop on the shared wait group. The
// caller cancels ctx once the receivers have stopped, so both finish what the
// pipeline already holds before the process exits.
func (s *stream[T]) run(ctx context.Context, workers *sync.WaitGroup) {
	workers.Add(2)
	go func() { defer workers.Done(); s.batcher.Run(ctx) }()
	go func() { defer workers.Done(); s.drainLoop(ctx) }()
}

// drainLoop offers WAL contents back to the ring buffer.
//
// A failure here is expected and routine: the buffer being full is exactly why
// the WAL has content. It is logged at debug so a busy collector does not fill
// its own logs with its own backpressure.
func (s *stream[T]) drainLoop(ctx context.Context) {
	ticker := time.NewTicker(drainInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if s.wal.Size() == 0 {
				continue
			}
			if err := s.ingress.Drain(ctx); err != nil && ctx.Err() == nil {
				s.logger.Debug("wal drain incomplete",
					"kind", s.kind, "error", err, "wal_bytes", s.wal.Size())
			}
		}
	}
}

func (s *stream[T]) close() {
	if err := s.wal.Close(); err != nil {
		s.logger.Warn("wal did not close cleanly", "kind", s.kind, "error", err)
	}
}

// report writes one stats line for this stream.
func (s *stream[T]) report(logger *slog.Logger) {
	in := s.ingress.Stats()
	out := s.batcher.Stats()
	logger.Info("pipeline stats",
		"kind", s.kind,
		"accepted", in.Accepted,
		"spilled", in.Spilled,
		"dropped", in.Dropped,
		"drained", in.Drained,
		"flushed", out.Flushed,
		"batches", out.Batches,
		"flush_failures", out.FlushFailures,
		"lost", out.Lost,
		"wal_corrupt", s.wal.Corruptions(),
		"wal_bytes", s.wal.Size())
}

// stats is this stream's counters, flattened for the self-monitoring reporter.
//
// It exists beside report rather than inside it because the two have different
// jobs: the log line is for a person tailing the collector, and these numbers
// are stored, charted and alerted on.
func (s *stream[T]) stats() telemetry.PipelineStats {
	in := s.ingress.Stats()
	out := s.batcher.Stats()
	return telemetry.PipelineStats{
		Kind:          s.kind,
		Accepted:      in.Accepted,
		Spilled:       in.Spilled,
		Dropped:       in.Dropped,
		Drained:       in.Drained,
		Flushed:       out.Flushed,
		FlushFailures: out.FlushFailures,
		Lost:          out.Lost,
		WALCorrupt:    s.wal.Corruptions(),
		WALBytes:      s.wal.Size(),
	}
}

// streamReporter is the part of a stream that does not depend on its record
// type, so the supervisor loops can hold all three in one slice.
type streamReporter interface {
	report(logger *slog.Logger)
	stats() telemetry.PipelineStats
	close()
}
