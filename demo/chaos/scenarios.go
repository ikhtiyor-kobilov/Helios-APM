package chaos

import (
	"fmt"
	"sort"
	"time"
)

// Change is the deploy or config event a scenario reports alongside its
// failure. Change Intelligence is only demonstrable when something actually
// changed, so a scenario that spikes latency also says what shipped.
type Change struct {
	Kind            string `json:"kind"`
	Service         string `json:"service"`
	Version         string `json:"version"`
	PreviousVersion string `json:"previous_version"`
	Title           string `json:"title"`
	Author          string `json:"author"`
}

// Scenario is a scripted incident.
type Scenario struct {
	Name         string             `json:"name"`
	Title        string             `json:"title"`
	Description  string             `json:"description"`
	Demonstrates string             `json:"demonstrates"`
	Duration     time.Duration      `json:"duration"`
	Profiles     map[string]Profile `json:"profiles"`
	Change       *Change            `json:"change,omitempty"`
}

// Validate checks that every profile in the scenario is applicable.
func (s Scenario) Validate() error {
	if s.Name == "" {
		return fmt.Errorf("scenario has no name")
	}
	if s.Duration <= 0 {
		return fmt.Errorf("scenario %s has no duration", s.Name)
	}
	if len(s.Profiles) == 0 {
		return fmt.Errorf("scenario %s changes nothing", s.Name)
	}
	for service, p := range s.Profiles {
		if err := p.Validate(); err != nil {
			return fmt.Errorf("scenario %s, service %s: %w", s.Name, service, err)
		}
	}
	return nil
}

// scenarios is the catalogue. Each one targets a specific capability of the
// analysis engine, so a demo can show cause and effect rather than a wall of
// red.
var scenarios = map[string]Scenario{
	"deploy-regression": {
		Name:  "deploy-regression",
		Title: "Deploy regression",
		Description: "payment v2.4.1 ships a query without its index; p99 jumps " +
			"from 4ms to roughly 290ms while the error rate stays flat.",
		Demonstrates: "Change Intelligence: the regression is joined to the deploy " +
			"that caused it, seconds before the symptom.",
		Duration: 10 * time.Minute,
		Profiles: map[string]Profile{
			"payment": {
				ExtraLatency:  285 * time.Millisecond,
				LatencyJitter: 40 * time.Millisecond,
				SlowRate:      0.92,
				Version:       "v2.4.1",
			},
		},
		Change: &Change{
			Kind:            "deploy",
			Service:         "payment",
			Version:         "v2.4.1",
			PreviousVersion: "v2.4.0",
			Title:           "Add settlement reconciliation query",
			Author:          "payments-team",
		},
	},

	"db-slowdown": {
		Name:        "db-slowdown",
		Title:       "Database slowdown",
		Description: "PostgreSQL degrades; every service that touches it slows in proportion to how much it queries.",
		Demonstrates: "Attribution down a dependency chain: the symptom appears in " +
			"checkout, the cause is two hops away.",
		Duration: 8 * time.Minute,
		Profiles: map[string]Profile{
			"payment":   {ExtraLatency: 120 * time.Millisecond, LatencyJitter: 60 * time.Millisecond, SlowRate: 0.8},
			"inventory": {ExtraLatency: 180 * time.Millisecond, LatencyJitter: 80 * time.Millisecond, SlowRate: 0.85},
		},
	},

	"error-burst": {
		Name:        "error-burst",
		Title:       "Error burst",
		Description: "inventory starts returning 500s for roughly a third of requests.",
		Demonstrates: "Error propagation through the service graph and the effect on " +
			"the availability error budget.",
		Duration: 6 * time.Minute,
		Profiles: map[string]Profile{
			"inventory": {ErrorRate: 0.34},
		},
	},

	"cascade-failure": {
		Name:        "cascade-failure",
		Title:       "Cascading failure",
		Description: "auth becomes unavailable; every service that authenticates a request fails with it.",
		Demonstrates: "A single point of failure turning the whole graph critical, and " +
			"RCA picking the root rather than the loudest symptom.",
		Duration: 4 * time.Minute,
		Profiles: map[string]Profile{
			"auth": {Unavailable: true},
		},
	},

	"memory-leak": {
		Name:        "memory-leak",
		Title:       "Slow degradation",
		Description: "checkout degrades gradually rather than breaking, the way a leak or a growing cache does.",
		Demonstrates: "Baseline deviation: too small to trip a static threshold, clearly " +
			"abnormal against the learned seasonal baseline.",
		Duration: 20 * time.Minute,
		Profiles: map[string]Profile{
			"checkout": {ExtraLatency: 45 * time.Millisecond, LatencyJitter: 30 * time.Millisecond, SlowRate: 0.6},
		},
	},
}

// Scenario returns a scenario by name.
func Get(name string) (Scenario, bool) {
	s, ok := scenarios[name]
	return s, ok
}

// List returns every scenario, ordered by name so the console renders a stable
// list.
func List() []Scenario {
	out := make([]Scenario, 0, len(scenarios))
	for _, s := range scenarios {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
