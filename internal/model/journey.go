package model

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// Journey is a business journey: transactions a customer goes through in
// order, read as a funnel.
//
// A transaction answers "did checkout work"; a journey answers "of the people
// who put something in the cart, how many paid", which is the question the
// business asks when checkout works and the money still does not arrive. Each
// step is a business transaction — a service's entry point, named as the
// transaction list names it — and a user counts at a step when they did it
// after every earlier step, inside the journey's window.
//
// The user is read from the entry span's attributes (the same ones the
// business report reads, enduser.id first). A transaction whose spans carry no
// user cannot be a step anybody is counted at, and the funnel says so rather
// than counting zero as a fact about customers.
type Journey struct {
	ID    int64         `json:"id"`
	Name  string        `json:"name"`
	Steps []JourneyStep `json:"steps"`
	// WindowMinutes is how long a user has from the first step to the last.
	WindowMinutes int    `json:"window_minutes"`
	Note          string `json:"note"`

	CreatedBy *int64    `json:"created_by,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// JourneyStep is one business transaction in a journey.
type JourneyStep struct {
	Service     string `json:"service"`
	Transaction string `json:"transaction"`
}

const (
	// MaxJourneySteps bounds a journey: every step is a condition in one
	// funnel scan, and a journey longer than this is a sitemap.
	MaxJourneySteps = 10
	// DefaultJourneyWindow is half an hour, a shopping session.
	DefaultJourneyWindow = 30
	// MaxJourneyWindow is a day; past that it is two visits, not a journey.
	MaxJourneyWindow = 24 * 60
)

// Normalize trims what a form leaves behind and fills the default window.
func (j *Journey) Normalize() {
	j.Name = strings.TrimSpace(j.Name)
	j.Note = strings.TrimSpace(j.Note)
	for i := range j.Steps {
		j.Steps[i].Service = strings.TrimSpace(j.Steps[i].Service)
		j.Steps[i].Transaction = strings.TrimSpace(j.Steps[i].Transaction)
	}
	if j.WindowMinutes == 0 {
		j.WindowMinutes = DefaultJourneyWindow
	}
}

// Validate refuses a journey that is not a funnel.
func (j Journey) Validate() error {
	switch {
	case j.Name == "":
		return fmt.Errorf("%w: a journey needs a name", ErrInvalid)
	case len(j.Name) > 200:
		return fmt.Errorf("%w: a name is at most 200 characters", ErrInvalid)
	case len(j.Steps) < 2:
		return fmt.Errorf("%w: a journey has at least two steps", ErrInvalid)
	case len(j.Steps) > MaxJourneySteps:
		return fmt.Errorf("%w: a journey has at most %d steps", ErrInvalid, MaxJourneySteps)
	case j.WindowMinutes < 1 || j.WindowMinutes > MaxJourneyWindow:
		return fmt.Errorf("%w: the window is 1 to %d minutes", ErrInvalid, MaxJourneyWindow)
	}
	for i, s := range j.Steps {
		if s.Service == "" || s.Transaction == "" {
			return fmt.Errorf("%w: step %d needs a service and a transaction", ErrInvalid, i+1)
		}
		if len(s.Transaction) > 512 {
			return fmt.Errorf("%w: step %d's transaction is longer than 512 characters", ErrInvalid, i+1)
		}
	}
	return nil
}

// Services is every service a step names, sorted and once each: what a
// caller must be allowed to see to see the journey.
func (j Journey) Services() []string {
	out := make([]string, 0, len(j.Steps))
	for _, s := range j.Steps {
		out = append(out, s.Service)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// JourneyFilter is what a journey's funnel is read over.
type JourneyFilter struct {
	Range       TimeRange
	Environment string
	// UserAttributes name the person behind a request, first non-empty wins
	// (DefaultUserAttributes, or the instance's own).
	UserAttributes []string
}

// FunnelStep is one step of a journey's funnel over a window.
type FunnelStep struct {
	JourneyStep
	// Users did this step after every earlier one, inside the window.
	Users uint64 `json:"users"`
	// Conversion is Users over the previous step's; 1 for the first.
	Conversion float64 `json:"conversion"`
	// Overall is Users over the first step's.
	Overall float64 `json:"overall"`
}

// Funnel is a journey read over a window.
type Funnel struct {
	Journey Journey      `json:"journey"`
	Range   TimeRange    `json:"range"`
	Steps   []FunnelStep `json:"steps"`
	// Identified is how many entry spans of the first step carried a user
	// attribute, out of Calls of them. Zero of many is a funnel that cannot
	// be read, not one nobody walked through.
	Identified uint64 `json:"identified"`
	Calls      uint64 `json:"calls"`
}

// FunnelFromLevels turns the funnel scan's answer — how many users got as far
// as each level, by the deepest level they reached — into per-step counts.
// A user who reached level 3 also did steps 1 and 2.
func FunnelFromLevels(steps []JourneyStep, byLevel map[int]uint64) []FunnelStep {
	out := make([]FunnelStep, len(steps))
	var reached uint64
	for i := len(steps) - 1; i >= 0; i-- {
		reached += byLevel[i+1]
		out[i] = FunnelStep{JourneyStep: steps[i], Users: reached}
	}
	for i := range out {
		switch {
		case i == 0:
			if out[0].Users > 0 {
				out[0].Conversion, out[0].Overall = 1, 1
			}
		default:
			if prev := out[i-1].Users; prev > 0 {
				out[i].Conversion = float64(out[i].Users) / float64(prev)
			}
			if first := out[0].Users; first > 0 {
				out[i].Overall = float64(out[i].Users) / float64(first)
			}
		}
	}
	return out
}
