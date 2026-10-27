package rca_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/intelligence/rca"
	"github.com/helios-io/helios/internal/model"
)

var (
	start  = time.Date(2026, 9, 2, 14, 0, 0, 0, time.UTC)
	window = model.TimeRange{From: start, To: start.Add(2 * time.Hour)}
)

const (
	ms      = float64(time.Millisecond)
	buckets = 120
)

// step builds a two-hour minute series that sits at before until the given
// bucket and at after from then on: a deploy regression with no noise, so a
// test can state exactly what the answer should be.
func step(before, after float64, at int) []model.REDPoint {
	points := make([]model.REDPoint, buckets)
	for i := range points {
		v := before
		if i >= at {
			v = after
		}
		points[i] = model.REDPoint{
			Timestamp: start.Add(time.Duration(i) * time.Minute),
			RED: model.NewRED(600, 0, model.Quantiles{
				P50: uint64(v / 2),
				P95: uint64(v * 0.9),
				P99: uint64(v),
			}, time.Minute),
		}
	}
	return points
}

// flat is a series that never moves: the shape of a service that had nothing
// to do with the incident.
func flat(at float64) []model.REDPoint { return step(at, at, buckets) }

type fakeStore struct {
	topology model.Topology
	// series is keyed by service name, or by "client->server" for an edge.
	series map[string][]model.REDPoint
	calls  []string
}

func (f *fakeStore) Topology(context.Context, model.TopologyFilter) (model.Topology, error) {
	return f.topology, nil
}

func (f *fakeStore) RED(_ context.Context, filter model.REDFilter) (model.REDSeries, error) {
	f.calls = append(f.calls, filter.Service)
	return model.REDSeries{
		Service:     filter.Service,
		Operation:   filter.Operation,
		Range:       filter.Range,
		StepSeconds: int(filter.Step.Seconds()),
		Points:      f.series[filter.Service],
	}, nil
}

func (f *fakeStore) EdgeRED(_ context.Context, filter model.EdgeREDFilter) (model.REDSeries, error) {
	key := filter.Client + "->" + filter.Server
	f.calls = append(f.calls, key)
	return model.REDSeries{
		Service:     key,
		Range:       filter.Range,
		StepSeconds: int(filter.Step.Seconds()),
		Points:      f.series[key],
	}, nil
}

type fakeChangeLog struct {
	events []model.ChangeEvent
	err    error
}

func (f *fakeChangeLog) Changes(context.Context, model.ChangeFilter) ([]model.ChangeEvent, error) {
	return f.events, f.err
}

func node(name, kind string) model.TopologyNode {
	return model.TopologyNode{Name: name, Kind: kind, LastSeen: start}
}

func edge(client, server, connection string) model.TopologyEdge {
	return model.TopologyEdge{Client: client, Server: server, ConnectionType: connection}
}

// deployTopology is checkout -> payment -> postgres, with an inventory service
// hanging off checkout that had nothing to do with anything.
func deployTopology() model.Topology {
	return model.Topology{
		Range: window,
		Nodes: []model.TopologyNode{
			node("checkout", model.NodeService),
			node("payment", model.NodeService),
			node("inventory", model.NodeService),
			node("postgres", model.NodeInfrastructure),
		},
		Edges: []model.TopologyEdge{
			edge("checkout", "payment", "http"),
			edge("checkout", "inventory", "http"),
			edge("payment", "postgres", "db"),
		},
	}
}

func analyzer(t *testing.T, store rca.SpanStore, log rca.ChangeLog) *rca.Analyzer {
	t.Helper()
	a, err := rca.New(rca.Options{
		Store:   store,
		Changes: log,
		Logger:  slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return a
}

func request() model.RCARequest {
	return model.RCARequest{
		Symptom: model.RCASymptom{Service: "checkout", Metric: model.MetricLatencyP99},
		Range:   window,
	}
}

func TestAnalyze_RanksTheServiceThatMovedFirstAndExplainsMost(t *testing.T) {
	store := &fakeStore{
		topology: deployTopology(),
		series: map[string][]model.REDPoint{
			"checkout":          step(120*ms, 380*ms, 60),
			"payment":           step(40*ms, 290*ms, 59),
			"inventory":         flat(15 * ms),
			"payment->postgres": step(4*ms, 240*ms, 59),
		},
	}
	deploy := model.ChangeEvent{
		ID: 1, Kind: model.ChangeDeploy, Service: "payment", Version: "v2.4.1",
		OccurredAt: start.Add(59 * time.Minute).Add(-23 * time.Second),
	}
	a := analyzer(t, store, &fakeChangeLog{events: []model.ChangeEvent{deploy}})

	result, err := a.Analyze(context.Background(), request())
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}

	if result.Algorithm != model.RCAAlgorithm {
		t.Errorf("algorithm = %q, want %q: an answer must say which rules made it", result.Algorithm, model.RCAAlgorithm)
	}
	if result.ChangePoint == nil {
		t.Fatal("no change point found for the symptom")
	}
	if want := start.Add(60 * time.Minute); result.ChangePoint.Timestamp != want {
		t.Errorf("symptom change point at %s, want %s", result.ChangePoint.Timestamp, want)
	}
	if len(result.Causes) == 0 {
		t.Fatal("no causes returned")
	}

	top := result.Causes[0]
	if top.Service != "payment" {
		t.Fatalf("top cause is %q, want payment: %+v", top.Service, result.Causes)
	}
	if top.Evidence.Correlation < 0.9 {
		t.Errorf("correlation = %.3f, want a strong one", top.Evidence.Correlation)
	}
	if top.Evidence.Contribution < 0.8 || top.Evidence.Contribution > 1.2 {
		t.Errorf("contribution = %.3f, want ~1", top.Evidence.Contribution)
	}
	if top.Evidence.LeadSeconds != 60 {
		t.Errorf("lead = %.0fs, want 60s", top.Evidence.LeadSeconds)
	}
	if top.Change == nil || top.Change.Version != "v2.4.1" {
		t.Errorf("change = %+v, want the v2.4.1 deploy attached", top.Change)
	}
	if top.Evidence.ChangeProximitySeconds == nil || *top.Evidence.ChangeProximitySeconds != 23 {
		t.Errorf("change proximity = %v, want 23s", top.Evidence.ChangeProximitySeconds)
	}
	if top.Score < 0.7 {
		t.Errorf("score = %.3f, want a confident one for a textbook regression", top.Score)
	}

	for _, c := range result.Causes {
		if c.Service == "inventory" {
			t.Errorf("inventory was blamed with score %.3f despite never moving", c.Score)
		}
	}
}

func TestAnalyze_ScoreIsExactlyTheSumOfItsComponents(t *testing.T) {
	// The console shows the components under the score. If they did not add up
	// an operator would stop trusting both.
	store := &fakeStore{
		topology: deployTopology(),
		series: map[string][]model.REDPoint{
			"checkout":          step(120*ms, 380*ms, 60),
			"payment":           step(40*ms, 290*ms, 59),
			"payment->postgres": step(4*ms, 240*ms, 59),
		},
	}
	a := analyzer(t, store, nil)

	result, err := a.Analyze(context.Background(), request())
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	weights := result.Weights.Correlation + result.Weights.Contribution +
		result.Weights.LeadTime + result.Weights.ChangeProximity
	if math.Abs(weights-1) > 1e-9 {
		t.Errorf("weights sum to %v, want 1: %+v", weights, result.Weights)
	}
	for _, c := range result.Causes {
		got := c.Evidence.Components
		sum := got.Correlation + got.Contribution + got.LeadTime + got.ChangeProximity
		if diff := sum - c.Score; diff > 1e-9 || diff < -1e-9 {
			t.Errorf("%s: components sum to %.6f, score is %.6f", c.Subject(), sum, c.Score)
		}
	}
}

func TestAnalyze_PrefersACandidateThatMovedBeforeTheSymptom(t *testing.T) {
	// Two services moved by the same amount and correlate equally well. The
	// one that moved after the symptom is an effect, not a cause, and the
	// ranking is the only thing that separates them.
	store := &fakeStore{
		topology: model.Topology{
			Range: window,
			Nodes: []model.TopologyNode{
				node("checkout", model.NodeService),
				node("early", model.NodeService),
				node("late", model.NodeService),
			},
			Edges: []model.TopologyEdge{
				edge("checkout", "early", "http"),
				edge("checkout", "late", "http"),
			},
		},
		series: map[string][]model.REDPoint{
			"checkout": step(100*ms, 300*ms, 60),
			"early":    step(20*ms, 220*ms, 57),
			"late":     step(20*ms, 220*ms, 64),
		},
	}
	a := analyzer(t, store, nil)

	result, err := a.Analyze(context.Background(), request())
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if len(result.Causes) < 2 {
		t.Fatalf("got %d causes, want both candidates", len(result.Causes))
	}
	if result.Causes[0].Service != "early" {
		t.Errorf("ranked %q first, want early", result.Causes[0].Service)
	}
	if result.Causes[0].Evidence.LeadSeconds <= 0 {
		t.Errorf("early lead = %.0fs, want positive", result.Causes[0].Evidence.LeadSeconds)
	}
	if result.Causes[1].Evidence.LeadSeconds >= 0 {
		t.Errorf("late lead = %.0fs, want negative", result.Causes[1].Evidence.LeadSeconds)
	}
}

func TestAnalyze_NamesAnUninstrumentedDependencyThroughItsCallers(t *testing.T) {
	// PostgreSQL emits no spans. The only evidence it exists is the edge, and
	// the only way it can be named as a cause is through that edge.
	store := &fakeStore{
		topology: deployTopology(),
		series: map[string][]model.REDPoint{
			"checkout":          step(120*ms, 380*ms, 60),
			"payment":           step(40*ms, 290*ms, 59),
			"payment->postgres": step(4*ms, 287*ms, 58),
		},
	}
	a := analyzer(t, store, nil)

	result, err := a.Analyze(context.Background(), request())
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}

	var found *model.RCACause
	for i := range result.Causes {
		if result.Causes[i].Kind == model.CauseCall && result.Causes[i].Server == "postgres" {
			found = &result.Causes[i]
		}
	}
	if found == nil {
		t.Fatalf("the payment -> postgres call was not among the causes: %+v", result.Causes)
	}
	if found.Client != "payment" {
		t.Errorf("client = %q, want payment", found.Client)
	}
	if !strings.Contains(found.Summary, "postgres") {
		t.Errorf("summary %q does not name postgres", found.Summary)
	}
}

func TestAnalyze_StopsAtTheHopLimit(t *testing.T) {
	// Four hops away, a correlation is more likely to be shared load than
	// causation, and the candidate set has to stop somewhere.
	store := &fakeStore{
		topology: model.Topology{
			Range: window,
			Nodes: []model.TopologyNode{
				node("checkout", model.NodeService), node("a", model.NodeService),
				node("b", model.NodeService), node("c", model.NodeService),
				node("d", model.NodeService),
			},
			Edges: []model.TopologyEdge{
				edge("checkout", "a", "http"), edge("a", "b", "http"),
				edge("b", "c", "http"), edge("c", "d", "http"),
			},
		},
		series: map[string][]model.REDPoint{
			"checkout": step(100*ms, 300*ms, 60),
			"a":        step(20*ms, 220*ms, 59),
			"b":        step(20*ms, 220*ms, 59),
			"c":        step(20*ms, 220*ms, 59),
			"d":        step(20*ms, 220*ms, 59),
		},
	}
	a := analyzer(t, store, nil)

	result, err := a.Analyze(context.Background(), request())
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	for _, c := range result.Causes {
		if c.Service == "d" {
			t.Errorf("d is four hops away and was still considered")
		}
		if c.Hops > 3 {
			t.Errorf("%s is %d hops away, past the limit", c.Subject(), c.Hops)
		}
	}
	if len(store.calls) == 0 {
		t.Fatal("no series were fetched")
	}
	for _, name := range store.calls {
		if name == "d" {
			t.Error("a series was fetched for a service outside the hop limit")
		}
	}
}

func TestAnalyze_WithoutAChangeLogStillAnswers(t *testing.T) {
	// The control plane is optional: the API serves the span store even when
	// PostgreSQL is down, and RCA has to degrade rather than fail.
	store := &fakeStore{
		topology: deployTopology(),
		series: map[string][]model.REDPoint{
			"checkout":          step(120*ms, 380*ms, 60),
			"payment":           step(40*ms, 290*ms, 59),
			"payment->postgres": step(4*ms, 240*ms, 59),
		},
	}
	a := analyzer(t, store, nil)

	result, err := a.Analyze(context.Background(), request())
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if len(result.Causes) == 0 || result.Causes[0].Service != "payment" {
		t.Fatalf("payment was not identified without a change log: %+v", result.Causes)
	}
	if result.Causes[0].Evidence.Components.ChangeProximity != 0 {
		t.Error("change proximity scored without a change log")
	}
	if len(result.Notes) == 0 {
		t.Error("a missing change log should be reported in the notes")
	}
}

func TestAnalyze_SurvivesAChangeLogThatFails(t *testing.T) {
	store := &fakeStore{
		topology: deployTopology(),
		series: map[string][]model.REDPoint{
			"checkout":          step(120*ms, 380*ms, 60),
			"payment":           step(40*ms, 290*ms, 59),
			"payment->postgres": step(4*ms, 240*ms, 59),
		},
	}
	a := analyzer(t, store, &fakeChangeLog{err: errors.New("postgres is down")})

	result, err := a.Analyze(context.Background(), request())
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if len(result.Causes) == 0 {
		t.Fatal("a failing change log took the whole answer with it")
	}
	if len(result.Notes) == 0 {
		t.Error("a failing change log should be reported in the notes")
	}
}

func TestAnalyze_WithoutTelemetryForTheSymptom(t *testing.T) {
	store := &fakeStore{topology: deployTopology(), series: map[string][]model.REDPoint{}}
	a := analyzer(t, store, nil)

	_, err := a.Analyze(context.Background(), request())
	if !errors.Is(err, model.ErrNotFound) {
		t.Errorf("error = %v, want ErrNotFound for a service with no data", err)
	}
}

func TestAnalyze_WithoutARegimeShiftSaysSo(t *testing.T) {
	// Someone will ask why a service is slow during a window in which nothing
	// changed. That answer has to be "nothing changed", not a ranked list of
	// innocents.
	store := &fakeStore{
		topology: deployTopology(),
		series: map[string][]model.REDPoint{
			"checkout":          flat(120 * ms),
			"payment":           flat(40 * ms),
			"payment->postgres": flat(4 * ms),
		},
	}
	a := analyzer(t, store, nil)

	result, err := a.Analyze(context.Background(), request())
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if result.ChangePoint != nil {
		t.Errorf("a change point was reported for a flat series: %+v", result.ChangePoint)
	}
	if len(result.Causes) != 0 {
		t.Errorf("causes were ranked with nothing to explain: %+v", result.Causes)
	}
	if !strings.Contains(strings.ToLower(result.Narrative), "no ") {
		t.Errorf("narrative = %q, want it to say nothing changed", result.Narrative)
	}
}

func TestAnalyze_RejectsARequestWithoutAService(t *testing.T) {
	a := analyzer(t, &fakeStore{topology: deployTopology()}, nil)
	if _, err := a.Analyze(context.Background(), model.RCARequest{Range: window}); err == nil {
		t.Error("Analyze accepted a request with no symptom service")
	}
}

func TestAnalyze_BoundsTheNumberOfCauses(t *testing.T) {
	topo := model.Topology{Range: window, Nodes: []model.TopologyNode{node("checkout", model.NodeService)}}
	series := map[string][]model.REDPoint{"checkout": step(100*ms, 300*ms, 60)}
	for _, name := range []string{"a", "b", "c", "d", "e", "f"} {
		topo.Nodes = append(topo.Nodes, node(name, model.NodeService))
		topo.Edges = append(topo.Edges, edge("checkout", name, "http"))
		series[name] = step(20*ms, 220*ms, 59)
	}
	a := analyzer(t, &fakeStore{topology: topo, series: series}, nil)

	result, err := a.Analyze(context.Background(), model.RCARequest{
		Symptom:   model.RCASymptom{Service: "checkout"},
		Range:     window,
		MaxCauses: 3,
	})
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if len(result.Causes) != 3 {
		t.Errorf("got %d causes, want the requested 3", len(result.Causes))
	}
}

func TestAnalyze_NarrativeCarriesTheNumbers(t *testing.T) {
	store := &fakeStore{
		topology: deployTopology(),
		series: map[string][]model.REDPoint{
			"checkout":          step(120*ms, 380*ms, 60),
			"payment":           step(40*ms, 290*ms, 59),
			"payment->postgres": step(4*ms, 240*ms, 59),
		},
	}
	deploy := model.ChangeEvent{
		ID: 1, Kind: model.ChangeDeploy, Service: "payment", Version: "v2.4.1",
		OccurredAt: start.Add(59 * time.Minute).Add(-23 * time.Second),
	}
	a := analyzer(t, store, &fakeChangeLog{events: []model.ChangeEvent{deploy}})

	result, err := a.Analyze(context.Background(), request())
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	for _, want := range []string{"payment", "v2.4.1", "checkout"} {
		if !strings.Contains(result.Narrative, want) {
			t.Errorf("narrative %q does not mention %q", result.Narrative, want)
		}
	}
}

// The console says the answer in the reader's language from the phrases;
// they must carry what the English carries, not a reduced version of it.
func TestAnalyze_PhrasesCarryTheSameAnswer(t *testing.T) {
	store := &fakeStore{
		topology: deployTopology(),
		series: map[string][]model.REDPoint{
			"checkout":          step(120*ms, 380*ms, 60),
			"payment":           step(40*ms, 290*ms, 59),
			"payment->postgres": step(4*ms, 240*ms, 59),
		},
	}
	deploy := model.ChangeEvent{
		ID: 1, Kind: model.ChangeDeploy, Service: "payment", Version: "v2.4.1",
		OccurredAt: start.Add(59 * time.Minute).Add(-23 * time.Second),
	}
	a := analyzer(t, store, &fakeChangeLog{events: []model.ChangeEvent{deploy}})

	result, err := a.Analyze(context.Background(), request())
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if result.NarrativePhrase == nil || result.NarrativePhrase.Key != "say.rca.narrative" {
		t.Fatalf("narrative phrase = %+v", result.NarrativePhrase)
	}
	if result.NarrativePhrase.Args["cause"] != result.Causes[0].Subject() {
		t.Errorf("phrase names %v, the English names %s", result.NarrativePhrase.Args["cause"], result.Causes[0].Subject())
	}
	for i, cause := range result.Causes {
		if cause.SummaryPhrase == nil {
			t.Fatalf("cause %d has no summary phrase", i)
		}
	}

	encoded, err := json.Marshal(result.Causes[0].SummaryPhrase)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, want := range []string{"say.rca.rose", "say.rca.change.earlier", "@changes.kind.deploy", "payment@v2.4.1", "say.rca.correlation"} {
		if !strings.Contains(string(encoded), want) {
			t.Errorf("summary phrase lacks %q: %s", want, encoded)
		}
	}
}

func TestAnalyze_NotesComeWithTheirPhrases(t *testing.T) {
	store := &fakeStore{
		topology: deployTopology(),
		series: map[string][]model.REDPoint{
			"checkout": step(120*ms, 380*ms, 60),
			"payment":  step(40*ms, 290*ms, 59),
		},
	}
	result, err := analyzer(t, store, nil).Analyze(context.Background(), request())
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if len(result.Notes) == 0 || len(result.NotePhrases) != len(result.Notes) {
		t.Fatalf("%d notes, %d phrases: they must pair one for one", len(result.Notes), len(result.NotePhrases))
	}
	if result.NotePhrases[0].Key != "say.rca.note.noChangeLog" {
		t.Errorf("first note phrase = %s", result.NotePhrases[0].Key)
	}
}
