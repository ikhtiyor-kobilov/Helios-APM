package causal

import (
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

func poolExhaustion(id int64, started time.Time) IncidentFeatures {
	return IncidentFeatures{
		IncidentID: id, Title: "order latency", RootComponent: "postgres",
		Dependency: "postgres", Fingerprints: []string{"abc123"},
		Services:          []string{"gateway", "order", "payment"},
		ChainLabels:       []string{"postgres", "payment", "order"},
		MetricSignature:   []string{"latency_p99:up", "pool:up"},
		DeploymentRelated: false, StartedAt: started,
	}
}

func TestSimilarityRecognisesTheSameProblem(t *testing.T) {
	now := time.Date(2026, 9, 6, 10, 0, 0, 0, time.UTC)
	current := poolExhaustion(200, now)
	previous := poolExhaustion(102, now.AddDate(0, 0, -30))
	previous.RootCause = "connection leak in the order service"
	previous.Resolution = "the leak was fixed in v2.7.4"

	score, matched := Similarity(current, previous, SimilarityWeights{})
	if score < 90 {
		t.Fatalf("similarity = %.1f for the same incident twice: %#v", score, matched)
	}
	// A number nobody can decompose is a number nobody acts on.
	if len(matched) < 4 {
		t.Fatalf("matched features = %#v, want the ones that produced the score", matched)
	}
}

func TestSimilarityRejectsADifferentProblem(t *testing.T) {
	now := time.Date(2026, 9, 6, 10, 0, 0, 0, time.UTC)
	current := poolExhaustion(200, now)
	other := IncidentFeatures{
		IncidentID: 55, RootComponent: "redis", Dependency: "redis",
		Fingerprints: []string{"zzz999"}, Services: []string{"cart"},
		ChainLabels: []string{"redis", "cart"}, MetricSignature: []string{"cache_miss:up"},
	}
	if score, _ := Similarity(current, other, SimilarityWeights{}); score > 20 {
		t.Fatalf("similarity = %.1f between a database and a cache outage", score)
	}
}

func TestMostSimilarRanksAndFloors(t *testing.T) {
	now := time.Date(2026, 9, 6, 10, 0, 0, 0, time.UTC)
	current := poolExhaustion(200, now)

	strong := poolExhaustion(102, now.AddDate(0, 0, -30))
	strong.RootCause = "connection leak"
	weak := IncidentFeatures{IncidentID: 3, RootComponent: "redis", Services: []string{"cart"}}
	itself := current

	got := MostSimilar(current, []IncidentFeatures{weak, strong, itself}, SimilarityWeights{}, 3)
	if len(got) != 1 {
		t.Fatalf("%d matches, want only the strong one: %#v", len(got), got)
	}
	if got[0].IncidentID != 102 {
		t.Fatalf("matched incident %d", got[0].IncidentID)
	}
	if got[0].RootCause != "connection leak" {
		t.Fatal("the previous root cause is the whole reason to show the match")
	}
}

func TestMostSimilarPrefersTheMoreRecentOfEqualMatches(t *testing.T) {
	now := time.Date(2026, 9, 6, 10, 0, 0, 0, time.UTC)
	current := poolExhaustion(200, now)
	older := poolExhaustion(1, now.AddDate(0, 0, -90))
	newer := poolExhaustion(2, now.AddDate(0, 0, -5))

	got := MostSimilar(current, []IncidentFeatures{older, newer}, SimilarityWeights{}, 1)
	if len(got) != 1 || got[0].IncidentID != 2 {
		t.Fatalf("got %#v, want the more recent of two equal matches", got)
	}
}

func TestJaccardAndPrefixOverlap(t *testing.T) {
	if got := jaccard([]string{"a", "b"}, []string{"b", "c"}); got != 1.0/3.0 {
		t.Fatalf("jaccard = %v, want one shared over three distinct", got)
	}
	if got := jaccard(nil, []string{"a"}); got != 0 {
		t.Fatalf("jaccard with an empty side = %v", got)
	}
	if got := prefixOverlap([]string{"a", "b", "c"}, []string{"a", "b", "z"}); got <= 0 {
		t.Fatalf("two chains with a shared root scored %v", got)
	}
	if got := prefixOverlap([]string{"a"}, []string{"z"}); got != 0 {
		t.Fatalf("two chains with different roots scored %v", got)
	}
}

func TestSimilarIncidentShape(t *testing.T) {
	// The API serves this straight, so the fields the console reads must be
	// filled by MostSimilar rather than by the handler.
	now := time.Date(2026, 9, 6, 10, 0, 0, 0, time.UTC)
	resolved := now.AddDate(0, 0, -29)
	previous := poolExhaustion(102, now.AddDate(0, 0, -30))
	previous.ResolvedAt = &resolved
	previous.Title = "INC-102 order latency"

	got := MostSimilar(poolExhaustion(200, now), []IncidentFeatures{previous}, SimilarityWeights{}, 1)
	var _ []model.SimilarIncident = got
	if got[0].Title == "" || got[0].ResolvedAt == nil {
		t.Fatalf("%#v", got[0])
	}
}
