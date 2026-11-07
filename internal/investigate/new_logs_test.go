package investigate

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/helios-io/helios/internal/model"
)

// fakeLogPatterns answers the new-pattern question and remembers it.
type fakeLogPatterns struct {
	patterns []model.LogPattern
	err      error
	filter   model.LogPatternFilter

	spikes      []model.LogPatternSpike
	spikeFilter model.LogPatternSpikeFilter
}

func (f *fakeLogPatterns) LogPatterns(_ context.Context, filter model.LogPatternFilter) ([]model.LogPattern, error) {
	f.filter = filter
	return f.patterns, f.err
}

func (f *fakeLogPatterns) LogPatternSpikes(_ context.Context, filter model.LogPatternSpikeFilter) ([]model.LogPatternSpike, error) {
	f.spikeFilter = filter
	return f.spikes, f.err
}

func TestInvestigatePutsAKnownLineWrittenFarMoreOftenOnTheTimeline(t *testing.T) {
	logs := &fakeLogPatterns{spikes: []model.LogPatternSpike{{
		LogPattern: model.LogPattern{
			Hash: "7", Template: "retrying the charge", Service: "payment",
			Environment: "production", Count: 900, Errors: 900, Level: "error", FirstSeen: at(2),
		},
		Before: 12, Ratio: 40,
	}}}
	engine := newEngine(t, cascadeStore(), func(o *Options) { o.Logs = logs })

	result, err := engine.Investigate(context.Background(), Request{Range: window(), Environment: "production"})
	if err != nil {
		t.Fatalf("Investigate: %v", err)
	}
	if f := logs.spikeFilter; f.Lookback != newLogLookback || f.MinRatio != logSpikeRatio || f.MinSeverity != model.SeverityWarn {
		t.Errorf("spike filter = %+v", f)
	}

	found := false
	for _, event := range result.Timeline {
		if event.Fingerprint == "log:7" && event.Attributes["spike"] == "40.0" {
			found = true
		}
	}
	if !found {
		t.Fatalf("the spike is not on the timeline: %+v", result.Timeline)
	}

	for _, candidate := range result.Candidates {
		if candidate.Component != "payment" {
			continue
		}
		for _, evidence := range candidate.Evidence {
			if evidence.Kind == model.EvidenceNewLogPattern && strings.Contains(evidence.Summary, "40.0 times its usual rate") {
				return
			}
		}
		t.Fatalf("the candidate has no evidence of the spike: %+v", candidate.Evidence)
	}
}

func TestInvestigatePutsNewLogShapesOnTheTimelineAndTheCandidate(t *testing.T) {
	logs := &fakeLogPatterns{patterns: []model.LogPattern{{
		Hash: "42", Template: "connection pool exhausted after <num> ms", Service: "payment",
		Environment: "production", Count: 37, Errors: 37, Level: "error", FirstSeen: at(2),
	}}}
	engine := newEngine(t, cascadeStore(), func(o *Options) { o.Logs = logs })

	result, err := engine.Investigate(context.Background(), Request{Range: window(), Environment: "production"})
	if err != nil {
		t.Fatalf("Investigate: %v", err)
	}

	f := logs.filter
	if f.Lookback != newLogLookback || f.MinSeverity != model.SeverityWarn || f.Range != window() {
		t.Errorf("filter = %+v, want the window, a %s lookback and warn and above", f, newLogLookback)
	}

	var onTimeline bool
	for _, e := range result.Timeline {
		if e.Type == model.EventLog && e.Service == "payment" && strings.Contains(e.Message, "pool exhausted") {
			onTimeline = e.Timestamp.Equal(at(2))
		}
	}
	if !onTimeline {
		t.Errorf("the new log shape is not on the timeline at its first sighting: %+v", result.Timeline)
	}

	var evidence *model.Evidence
	for _, candidate := range result.Candidates {
		if candidate.Component != "payment" {
			continue
		}
		for i := range candidate.Evidence {
			if candidate.Evidence[i].Kind == model.EvidenceNewLogPattern {
				evidence = &candidate.Evidence[i]
			}
		}
	}
	if evidence == nil {
		t.Fatalf("payment's candidate carries no new-log evidence: %+v", result.Candidates)
	}
	if evidence.Relation != model.RelationSupports || !strings.Contains(evidence.Summary, "37") {
		t.Errorf("evidence = %+v, want a supporting fact with the count in it", evidence)
	}
}

func TestInvestigateLeavesTheScoreAloneWhetherOrNotLogsAreRead(t *testing.T) {
	// The evidence is shown, never weighed: the ranking was calibrated
	// without logs and must not move until it is recalibrated with them.
	without, err := newEngine(t, cascadeStore()).Investigate(context.Background(), Request{Range: window()})
	if err != nil {
		t.Fatalf("Investigate: %v", err)
	}
	logs := &fakeLogPatterns{patterns: []model.LogPattern{{Hash: "1", Template: "boom", Service: "gateway", Level: "error", Count: 3, FirstSeen: at(1)}}}
	with, err := newEngine(t, cascadeStore(), func(o *Options) { o.Logs = logs }).Investigate(context.Background(), Request{Range: window()})
	if err != nil {
		t.Fatalf("Investigate: %v", err)
	}
	if without.RootCause.Component != with.RootCause.Component || without.RootCause.Score != with.RootCause.Score {
		t.Errorf("root cause moved: %s %.3f → %s %.3f",
			without.RootCause.Component, without.RootCause.Score, with.RootCause.Component, with.RootCause.Score)
	}
	if without.FirstBad.Event.ID != with.FirstBad.Event.ID {
		t.Errorf("first bad event moved: %s → %s", without.FirstBad.Event.ID, with.FirstBad.Event.ID)
	}
}

func TestInvestigateNotesALogStoreItCannotRead(t *testing.T) {
	logs := &fakeLogPatterns{err: errors.New("clickhouse is down")}
	result, err := newEngine(t, cascadeStore(), func(o *Options) { o.Logs = logs }).Investigate(context.Background(), Request{Range: window()})
	if err != nil {
		t.Fatalf("a log store that fails must not fail the investigation: %v", err)
	}
	if !strings.Contains(strings.Join(result.Notes, "\n"), "log") {
		t.Errorf("notes = %q, want one saying the logs could not be read", result.Notes)
	}
}
