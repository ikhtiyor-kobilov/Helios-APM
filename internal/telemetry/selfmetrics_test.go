package telemetry_test

import (
	"errors"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/telemetry"
)

type recordingSink struct {
	points []model.MetricPoint
	err    error
}

func (s *recordingSink) Push(points []model.MetricPoint) error {
	if s.err != nil {
		return s.err
	}
	s.points = append(s.points, points...)
	return nil
}

func reported(points []model.MetricPoint, name, stream string) (model.MetricPoint, bool) {
	for _, point := range points {
		if point.Name == name && point.Attributes["stream"] == stream {
			return point, true
		}
	}
	return model.MetricPoint{}, false
}

func TestSelfReporter_EmitsOnePointPerCounterPerStream(t *testing.T) {
	sink := &recordingSink{}
	started := time.Unix(1_800_000_000, 0)
	reporter := &telemetry.SelfReporter{
		Sink: sink, Environment: "production", InstanceID: "collector-1", StartedAt: started,
	}

	at := started.Add(time.Minute)
	err := reporter.Report(at,
		telemetry.PipelineStats{Kind: "spans", Accepted: 12, Dropped: 3, WALBytes: 4096},
		telemetry.PipelineStats{Kind: "logs", Accepted: 7},
	)
	if err != nil {
		t.Fatalf("Report: %v", err)
	}

	// Eight series per stream, and the streams are labelled rather than summed:
	// one number across three signals would hide the case this exists to make
	// visible, which is logs flowing while spans are being refused.
	if len(sink.points) != 16 {
		t.Fatalf("%d points, want 8 per stream", len(sink.points))
	}

	dropped, ok := reported(sink.points, telemetry.MetricDropped, "spans")
	if !ok {
		t.Fatal("no drop count for the span stream")
	}
	if dropped.Value != 3 {
		t.Errorf("dropped = %v, want 3", dropped.Value)
	}
	if dropped.ServiceName != telemetry.SelfServiceName {
		t.Errorf("service = %q, want the estate to see HELIOS as a service", dropped.ServiceName)
	}
	if dropped.DeploymentEnv != "production" || dropped.ServiceInstanceID != "collector-1" {
		t.Errorf("point is unlabelled: %+v", dropped)
	}
}

// A cumulative counter that restarts at zero reads as an enormous negative rate
// unless the point says when the series began.
func TestSelfReporter_MarksCountersCumulativeFromTheProcessStart(t *testing.T) {
	sink := &recordingSink{}
	started := time.Unix(1_800_000_000, 0)
	reporter := &telemetry.SelfReporter{Sink: sink, StartedAt: started}

	if err := reporter.Report(started.Add(time.Minute),
		telemetry.PipelineStats{Kind: "spans", Accepted: 1, WALBytes: 10}); err != nil {
		t.Fatalf("Report: %v", err)
	}

	accepted, _ := reported(sink.points, telemetry.MetricAccepted, "spans")
	if accepted.Kind != model.PointSum || !accepted.Monotonic {
		t.Errorf("accepted is %v, monotonic=%v; a counter must be a monotonic sum", accepted.Kind, accepted.Monotonic)
	}
	if accepted.Temporality != model.TemporalityCumulative {
		t.Errorf("accepted temporality = %v, want cumulative", accepted.Temporality)
	}
	if !accepted.StartTimestamp.Equal(started) {
		t.Errorf("start = %v, want the process start so a restart is not a negative rate", accepted.StartTimestamp)
	}

	// The WAL is a level: it falls when the sink recovers, and a counter would
	// make every recovery look like a restart.
	wal, _ := reported(sink.points, telemetry.MetricWALBytes, "spans")
	if wal.Kind != model.PointGauge {
		t.Errorf("wal_bytes is %v, want a gauge", wal.Kind)
	}
	if wal.Unit != "By" {
		t.Errorf("wal_bytes unit = %q, want bytes so the console scales it", wal.Unit)
	}
}

func TestSelfReporter_IsInertWithoutASink(t *testing.T) {
	// The metrics pillar can be switched off, and a collector configured that
	// way must not panic reporting to nowhere.
	var reporter *telemetry.SelfReporter
	if err := reporter.Report(time.Now(), telemetry.PipelineStats{Kind: "spans"}); err != nil {
		t.Fatalf("a nil reporter returned %v", err)
	}
	if err := (&telemetry.SelfReporter{}).Report(time.Now(), telemetry.PipelineStats{Kind: "spans"}); err != nil {
		t.Fatalf("a reporter with no sink returned %v", err)
	}
}

func TestSelfReporter_ReturnsTheSinksRefusal(t *testing.T) {
	// The stats loop logs it and moves on: the next tick carries the same
	// cumulative totals, so a refusal costs a sample and not a counter.
	sink := &recordingSink{err: errors.New("ring buffer full")}
	reporter := &telemetry.SelfReporter{Sink: sink}
	if err := reporter.Report(time.Now(), telemetry.PipelineStats{Kind: "spans"}); err == nil {
		t.Fatal("a refused push was reported as success")
	}
}
