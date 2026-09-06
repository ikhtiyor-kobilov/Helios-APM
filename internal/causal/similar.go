package causal

import (
	"math"
	"sort"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// "Have we seen this before?"
//
// The answer is worth more than most of this package: the previous time this
// happened, somebody wrote down what it was and what fixed it, and finding
// that note is faster than rediscovering it.
//
// The similarity is a hand-written feature vector with fixed weights. There is
// no embedding, no learned distance and nothing that improves with use — which
// means a match of 93 can be explained by listing which features matched, and
// that list is served with the number. A similarity nobody can decompose is a
// similarity nobody will act on.

// SimilarityWeights are the points each feature contributes. They sum to 100.
type SimilarityWeights struct {
	RootComponent    float64 `json:"root_component"`
	Dependency       float64 `json:"dependency"`
	Fingerprint      float64 `json:"error_fingerprint"`
	Topology         float64 `json:"topology"`
	CausalChain      float64 `json:"causal_chain"`
	MetricSignature  float64 `json:"metric_signature"`
	DeploymentDriven float64 `json:"deployment_pattern"`
}

// DefaultSimilarityWeights puts most of the weight on the root component and
// the error identity, because those are the two features that actually repeat:
// the same pool exhausts the same way every time, and the surrounding blast
// radius differs with the hour of day.
func DefaultSimilarityWeights() SimilarityWeights {
	return SimilarityWeights{
		RootComponent:    30,
		Dependency:       15,
		Fingerprint:      20,
		Topology:         15,
		CausalChain:      10,
		MetricSignature:  5,
		DeploymentDriven: 5,
	}
}

// IncidentFeatures is one incident reduced to what can be compared.
//
// It is built from a computed investigation, not from the incident row: the
// row's title is whatever an alert rule was called, and two outages with the
// same cause routinely have different titles.
type IncidentFeatures struct {
	IncidentID int64
	Title      string
	// RootComponent is the top-scoring candidate's component.
	RootComponent string
	Dependency    string
	// Fingerprints are the error identities seen in the incident.
	Fingerprints []string
	// Services is the blast radius.
	Services []string
	// ChainLabels is the causal chain, in order.
	ChainLabels []string
	// MetricSignature is the set of "metric:direction" pairs that moved, which
	// is what makes a saturation look different from a dependency outage even
	// on the same service.
	MetricSignature   []string
	DeploymentRelated bool

	RootCause  string
	Resolution string
	StartedAt  time.Time
	ResolvedAt *time.Time
}

// Similarity scores two incidents against each other and names what matched.
func Similarity(a, b IncidentFeatures, weights SimilarityWeights) (float64, []string) {
	if weights == (SimilarityWeights{}) {
		weights = DefaultSimilarityWeights()
	}

	var score float64
	var matched []string

	if a.RootComponent != "" && a.RootComponent == b.RootComponent {
		score += weights.RootComponent
		matched = append(matched, "the same root component: "+a.RootComponent)
	}
	if a.Dependency != "" && a.Dependency == b.Dependency {
		score += weights.Dependency
		matched = append(matched, "the same dependency: "+a.Dependency)
	}
	if shared := intersect(a.Fingerprints, b.Fingerprints); len(shared) > 0 {
		score += weights.Fingerprint
		matched = append(matched, "the same error fingerprint: "+shared[0])
	}
	if overlap := jaccard(a.Services, b.Services); overlap > 0 {
		score += weights.Topology * overlap
		matched = append(matched, "an overlapping blast radius")
	}
	if chainOverlap := prefixOverlap(a.ChainLabels, b.ChainLabels); chainOverlap > 0 {
		score += weights.CausalChain * chainOverlap
		matched = append(matched, "the same causal chain")
	}
	if signature := jaccard(a.MetricSignature, b.MetricSignature); signature > 0 {
		score += weights.MetricSignature * signature
		matched = append(matched, "the same metric signature")
	}
	if a.DeploymentRelated && b.DeploymentRelated {
		score += weights.DeploymentDriven
		matched = append(matched, "both followed a deployment")
	}

	return math.Round(score*10) / 10, matched
}

// MostSimilar ranks past incidents against the current one.
//
// The floor exists because a list of weak matches is worse than an empty one:
// an operator who opens three unrelated incidents from it stops trusting the
// feature entirely.
const similarityFloor = 35

// MostSimilar returns the past incidents worth reading, best first.
func MostSimilar(current IncidentFeatures, past []IncidentFeatures, weights SimilarityWeights, max int) []model.SimilarIncident {
	if max <= 0 {
		max = 3
	}

	out := make([]model.SimilarIncident, 0, len(past))
	for _, other := range past {
		if other.IncidentID == current.IncidentID {
			continue
		}
		score, matched := Similarity(current, other, weights)
		if score < similarityFloor {
			continue
		}
		out = append(out, model.SimilarIncident{
			IncidentID: other.IncidentID,
			Title:      other.Title,
			Similarity: score,
			Matched:    matched,
			RootCause:  other.RootCause,
			Resolution: other.Resolution,
			StartedAt:  other.StartedAt,
			ResolvedAt: other.ResolvedAt,
		})
	}

	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Similarity != out[j].Similarity {
			return out[i].Similarity > out[j].Similarity
		}
		// The more recent of two equal matches: it is likelier to describe the
		// system as it is now.
		return out[i].StartedAt.After(out[j].StartedAt)
	})
	if len(out) > max {
		out = out[:max]
	}
	return out
}

// jaccard is the overlap of two sets over their union, which is the right
// measure here because two incidents of very different sizes should not score
// highly just because the smaller one is contained in the larger.
func jaccard(a, b []string) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	set := make(map[string]struct{}, len(a))
	for _, v := range a {
		set[v] = struct{}{}
	}
	var shared int
	union := make(map[string]struct{}, len(a)+len(b))
	for _, v := range a {
		union[v] = struct{}{}
	}
	for _, v := range b {
		if _, ok := set[v]; ok {
			shared++
		}
		union[v] = struct{}{}
	}
	return float64(shared) / float64(len(union))
}

// prefixOverlap compares two causal chains from their roots, which is where
// they matter: two incidents that start in the same place and diverge later
// are the same incident with different luck.
func prefixOverlap(a, b []string) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	shortest := len(a)
	if len(b) < shortest {
		shortest = len(b)
	}
	var same int
	for i := 0; i < shortest; i++ {
		if a[i] != b[i] {
			break
		}
		same++
	}
	longest := len(a)
	if len(b) > longest {
		longest = len(b)
	}
	return float64(same) / float64(longest)
}

func intersect(a, b []string) []string {
	set := make(map[string]struct{}, len(a))
	for _, v := range a {
		if v != "" {
			set[v] = struct{}{}
		}
	}
	var out []string
	for _, v := range b {
		if _, ok := set[v]; ok {
			out = append(out, v)
		}
	}
	sort.Strings(out)
	return out
}
