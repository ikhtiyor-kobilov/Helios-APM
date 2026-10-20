package telemetry

import (
	"time"

	"github.com/helios-io/helios/internal/model"
)

// Self-monitoring: HELIOS's own pipeline health, ingested as a service like any
// other.
//
// A monitoring system that cannot be monitored is not one you can run, and the
// numbers that matter during an incident — WAL depth, drop counts, flush
// failures — were only ever present in a log line that has already scrolled.
//
// They go through the metrics ingress every exporter uses rather than being
// exposed on a /metrics endpoint for something else to scrape. That means one
// storage path instead of two, the metric explorer and the dashboard builder
// already know how to draw them, an alert rule can be written against them, and
// there is nothing extra to configure. The cost is that a collector whose
// pipeline is completely broken cannot report that it is broken — but a
// collector in that state cannot report anything at all, and the gap in the
// series is itself the signal.

// SelfServiceName is the service these points arrive under. It is a name
// nothing else can plausibly claim, and it sorts beside the estate it watches
// rather than hiding in a separate screen.
const SelfServiceName = "helios"

// PipelineStats is one stream's counters at a moment.
//
// It is a plain struct rather than the pipeline's own types so this package
// does not depend on the pipeline: the collector already holds both, and the
// dependency would be a cycle waiting to happen the first time the pipeline
// wants to report something itself.
type PipelineStats struct {
	// Kind is the signal: "spans", "logs", "metrics".
	Kind string

	Accepted      uint64
	Spilled       uint64
	Dropped       uint64
	Drained       uint64
	Flushed       uint64
	FlushFailures uint64
	Lost          uint64
	// WALCorrupt is segments the WAL cut short at a bad checksum on replay.
	WALCorrupt uint64

	// WALBytes is what is currently on disk for this stream — the one gauge
	// here, and the number that says whether a sink outage is being survived
	// or merely postponed.
	WALBytes int64
}

// MetricSink receives the points. pipeline.Ingress[model.MetricPoint]
// implements it; it is an interface so the reporter is tested against a slice.
type MetricSink interface {
	Push(points []model.MetricPoint) error
}

// metricNames are the series this emits. Named as constants because an alert
// rule and a dashboard panel both refer to them by string, and a typo in one
// of those is a rule that never fires.
const (
	MetricAccepted      = "helios.pipeline.accepted"
	MetricSpilled       = "helios.pipeline.spilled"
	MetricDropped       = "helios.pipeline.dropped"
	MetricDrained       = "helios.pipeline.drained"
	MetricFlushed       = "helios.pipeline.flushed"
	MetricFlushFailures = "helios.pipeline.flush_failures"
	MetricLost          = "helios.pipeline.lost"
	MetricWALBytes      = "helios.pipeline.wal_bytes"
	MetricWALCorrupt    = "helios.pipeline.wal_corrupt"
)

// SelfReporter turns pipeline counters into metric points.
//
// StartedAt is the process start, and it is carried on every cumulative point:
// a counter that goes backwards because the process restarted would otherwise
// read as an enormous negative rate, which is the one artefact that makes a
// self-reported counter untrustworthy.
type SelfReporter struct {
	Sink        MetricSink
	Environment string
	InstanceID  string
	StartedAt   time.Time
}

// Report pushes one point per counter per stream.
//
// An error is returned rather than logged: the caller is the stats loop, which
// already has a logger and already decides how loudly to complain about a
// pipeline that is refusing its own telemetry.
func (r *SelfReporter) Report(at time.Time, streams ...PipelineStats) error {
	if r == nil || r.Sink == nil || len(streams) == 0 {
		return nil
	}

	points := make([]model.MetricPoint, 0, len(streams)*8)
	for _, stream := range streams {
		for name, value := range map[string]uint64{
			MetricAccepted:      stream.Accepted,
			MetricSpilled:       stream.Spilled,
			MetricDropped:       stream.Dropped,
			MetricDrained:       stream.Drained,
			MetricFlushed:       stream.Flushed,
			MetricFlushFailures: stream.FlushFailures,
			MetricLost:          stream.Lost,
			MetricWALCorrupt:    stream.WALCorrupt,
		} {
			points = append(points, r.point(at, stream.Kind, name, float64(value), true))
		}
		// The WAL is a level, not a total: it goes down when the sink recovers,
		// and reporting it as a counter would make every recovery look like a
		// restart.
		points = append(points, r.point(at, stream.Kind, MetricWALBytes, float64(stream.WALBytes), false))
	}
	return r.Sink.Push(points)
}

func (r *SelfReporter) point(at time.Time, kind, name string, value float64, cumulative bool) model.MetricPoint {
	point := model.MetricPoint{
		Timestamp:         at,
		Name:              name,
		Unit:              "1",
		ServiceName:       SelfServiceName,
		ServiceInstanceID: r.InstanceID,
		DeploymentEnv:     r.Environment,
		ScopeName:         "helios.collector",
		Attributes:        map[string]string{"stream": kind},
		Value:             value,
	}
	if name == MetricWALBytes {
		point.Unit = "By"
	}
	if cumulative {
		point.Kind = model.PointSum
		point.Temporality = model.TemporalityCumulative
		point.Monotonic = true
		point.StartTimestamp = r.StartedAt
	} else {
		point.Kind = model.PointGauge
	}
	return point
}
