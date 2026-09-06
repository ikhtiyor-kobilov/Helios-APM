package causal

import (
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// The spec's worked example, end to end through the scorer: PostgreSQL slows
// down, payment times out, order and the gateway return 500. The database has
// to win, and the gateway has to lose.
func scenarioInput() ScoreInput {
	events := []model.SignalEvent{
		traced(at(3), model.EventDBSlowQuery, "payment", "postgres", "t1"),
		traced(at(7), model.EventTimeout, "payment", "", "t1"),
		traced(at(8), model.EventError, "order", "", "t1"),
		traced(at(9), model.EventError, "gateway", "", "t1"),
	}
	events[0].FirstBad = true

	graph := BuildGraph(events, GraphOptions{Topology: checkoutTopology()})
	return ScoreInput{
		Events:           events,
		Graph:            graph,
		Topology:         checkoutTopology(),
		FirstBadID:       events[0].ID,
		AffectedServices: []string{"gateway", "order", "payment"},
		TraceCoverage:    map[string]float64{"postgres": 0.91, "payment": 0.88, "order": 0.6, "gateway": 0.6},
		Saturation:       map[string]bool{"postgres": true},
	}
}

func candidateFor(candidates []model.RootCauseCandidate, component string) (model.RootCauseCandidate, bool) {
	for _, c := range candidates {
		if c.Component == component {
			return c, true
		}
	}
	return model.RootCauseCandidate{}, false
}

func TestScoreRanksTheDependencyAboveTheLoudestSymptom(t *testing.T) {
	candidates := Score(scenarioInput())
	if len(candidates) == 0 {
		t.Fatal("no candidates")
	}
	if candidates[0].Component != "postgres" {
		t.Fatalf("top candidate is %q, want postgres: %#v", candidates[0].Component, candidates)
	}

	postgres, _ := candidateFor(candidates, "postgres")
	gateway, ok := candidateFor(candidates, "gateway")
	if ok && gateway.Score >= postgres.Score {
		t.Fatalf("the gateway scored %.1f against postgres' %.1f", gateway.Score, postgres.Score)
	}
}

// A score is only worth anything if it can be recomputed from what is served
// beside it.
func TestScoreCarriesItsArithmetic(t *testing.T) {
	candidates := Score(scenarioInput())
	top := candidates[0]

	var available, earned, penalty float64
	for _, term := range top.Terms {
		if !term.Evaluable {
			continue
		}
		if term.Name == "competing_evidence" {
			penalty = term.Earned
			continue
		}
		available += term.Weight
		earned += term.Earned
		if term.Earned > 0 && term.Why == "" {
			t.Fatalf("term %q earned %.1f with no explanation", term.Name, term.Earned)
		}
	}
	if available == 0 {
		t.Fatal("no term was evaluable")
	}
	want := (earned - penalty) / available * 100
	if diff := want - top.Score; diff > 0.11 || diff < -0.11 {
		t.Fatalf("score = %.2f, recomputed %.2f from the terms", top.Score, want)
	}
	if top.ScoreLabel == "" {
		t.Fatal("the score must be labelled: a bare 92 gets read as a probability")
	}
}

// An instance with no change log must not have a ten-point hole in every
// score; the term leaves the denominator instead.
func TestScoreExcludesTermsItCouldNotJudge(t *testing.T) {
	in := scenarioInput()
	in.ChangeLogAvailable = false
	in.TraceCoverage = nil
	in.Saturation = nil

	candidates := Score(in)
	top := candidates[0]
	for _, term := range top.Terms {
		switch term.Name {
		case "deployment_correlation", "trace_evidence", "resource_saturation":
			if term.Evaluable {
				t.Fatalf("%s was judged with no data behind it", term.Name)
			}
			if term.Why == "" {
				t.Fatalf("%s is unevaluable with no reason given", term.Name)
			}
		}
	}
	if top.Score <= 0 {
		t.Fatalf("score collapsed to %.1f when three inputs were missing", top.Score)
	}
}

func TestScoreAttachesTheNearbyDeployment(t *testing.T) {
	in := scenarioInput()
	in.ChangeLogAvailable = true
	in.Changes = []model.ChangeEvent{{
		ID: 7, Kind: model.ChangeDeploy, Service: "payment", Version: "v2.8.1",
		OccurredAt: at(3).Add(-2 * time.Minute),
	}}

	payment, ok := candidateFor(Score(in), "payment")
	if !ok {
		t.Fatal("payment is not a candidate")
	}
	if payment.Change == nil {
		t.Fatal("the deploy two minutes before payment first moved was not attached")
	}
	if payment.Change.Version != "v2.8.1" {
		t.Fatalf("attached %q", payment.Change.Version)
	}
}

// A deploy that happened after the failure cannot have caused it.
func TestScoreIgnoresADeploymentAfterTheFailure(t *testing.T) {
	in := scenarioInput()
	in.ChangeLogAvailable = true
	in.Changes = []model.ChangeEvent{{
		ID: 8, Kind: model.ChangeDeploy, Service: "payment", Version: "v2.9.0",
		OccurredAt: at(9).Add(10 * time.Minute),
	}}

	payment, _ := candidateFor(Score(in), "payment")
	if payment.Change != nil {
		t.Fatalf("a deploy ten minutes later was blamed: %#v", payment.Change)
	}
}

// Two components moving at the same instant with no dependency between them is
// genuine ambiguity, and the score has to show it rather than pick one.
func TestScorePenalisesCompetingEvidence(t *testing.T) {
	events := []model.SignalEvent{
		traced(at(3), model.EventError, "billing", "", ""),
		traced(at(3), model.EventError, "search", "", ""),
		traced(at(20), model.EventError, "gateway", "", ""),
	}
	events[0].FirstBad = true

	candidates := Score(ScoreInput{
		Events:           events,
		Graph:            BuildGraph(events, GraphOptions{Topology: checkoutTopology()}),
		Topology:         checkoutTopology(),
		FirstBadID:       events[0].ID,
		AffectedServices: []string{"gateway"},
	})

	billing, ok := candidateFor(candidates, "billing")
	if !ok {
		t.Fatal("billing is not a candidate")
	}
	var penalised bool
	for _, term := range billing.Terms {
		if term.Name == "competing_evidence" && term.Earned > 0 {
			penalised = true
			if term.Why == "" {
				t.Fatal("a penalty with no explanation")
			}
		}
	}
	if !penalised {
		t.Fatalf("a simultaneous unrelated failure did not count against it: %#v", billing.Terms)
	}
}

// Requests and spans are context. Letting them nominate a candidate would put
// every service in the window on the list.
func TestScoreIgnoresContextEvents(t *testing.T) {
	events := []model.SignalEvent{
		traced(at(1), model.EventRequest, "cart", "", ""),
		traced(at(2), model.EventSpan, "search", "", ""),
		traced(at(3), model.EventTimeout, "payment", "", ""),
	}
	candidates := Score(ScoreInput{Events: events, Topology: checkoutTopology(), FirstBadID: events[2].ID})
	for _, c := range candidates {
		if c.Component == "cart" || c.Component == "search" {
			t.Fatalf("a context event nominated %q", c.Component)
		}
	}
}

func TestScoreIsStableAndBounded(t *testing.T) {
	in := scenarioInput()
	in.Max = 2

	first := Score(in)
	if len(first) != 2 {
		t.Fatalf("%d candidates, want the cap of 2", len(first))
	}
	second := Score(in)
	for i := range first {
		if first[i].Component != second[i].Component || first[i].Score != second[i].Score {
			t.Fatal("two runs over the same input disagreed")
		}
		if first[i].Score < 0 || first[i].Score > 100 {
			t.Fatalf("score %.1f is outside 0..100", first[i].Score)
		}
	}
}

func TestScoreWithNothingToRank(t *testing.T) {
	if got := Score(ScoreInput{}); len(got) != 0 {
		t.Fatalf("Score of nothing = %#v", got)
	}
}
