package model_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/helios-io/helios/internal/model"
)

func step(service, tx string) model.JourneyStep {
	return model.JourneyStep{Service: service, Transaction: tx}
}

func TestJourney_Validate(t *testing.T) {
	ok := model.Journey{Name: "Checkout", Steps: []model.JourneyStep{step("web", "GET /cart"), step("api", "POST /checkout")}}
	ok.Normalize()
	if err := ok.Validate(); err != nil {
		t.Fatalf("refused: %v", err)
	}
	if ok.WindowMinutes != model.DefaultJourneyWindow {
		t.Errorf("window = %d, want the default", ok.WindowMinutes)
	}

	many := make([]model.JourneyStep, model.MaxJourneySteps+1)
	for i := range many {
		many[i] = step("web", "GET /"+strings.Repeat("a", i+1))
	}
	for name, j := range map[string]model.Journey{
		"no name":       {Steps: ok.Steps},
		"one step":      {Name: "x", Steps: ok.Steps[:1]},
		"too many":      {Name: "x", Steps: many},
		"an empty step": {Name: "x", Steps: []model.JourneyStep{step("web", "GET /cart"), step("", "POST /checkout")}},
		"a long window": {Name: "x", Steps: ok.Steps, WindowMinutes: model.MaxJourneyWindow + 1},
	} {
		j.Normalize()
		if err := j.Validate(); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("%s: accepted, err = %v", name, err)
		}
	}
}

func TestJourney_Services(t *testing.T) {
	j := model.Journey{Steps: []model.JourneyStep{step("web", "GET /cart"), step("api", "POST /checkout"), step("web", "GET /done")}}
	got := j.Services()
	if len(got) != 2 || got[0] != "api" || got[1] != "web" {
		t.Fatalf("Services = %v, want [api web]", got)
	}
}

// Users reaching a level are the users who reached it or any later one: a
// funnel's count at each step is cumulative from the end.
func TestFunnelFromLevels(t *testing.T) {
	steps := []model.JourneyStep{step("web", "GET /cart"), step("api", "POST /checkout"), step("api", "POST /pay")}
	funnel := model.FunnelFromLevels(steps, map[int]uint64{1: 50, 2: 30, 3: 20})
	want := []uint64{100, 50, 20}
	for i, s := range funnel {
		if s.Users != want[i] {
			t.Fatalf("step %d users = %d, want %d (%+v)", i, s.Users, want[i], funnel)
		}
	}
	if funnel[0].Conversion != 1 || funnel[1].Conversion != 0.5 || funnel[2].Conversion != 0.4 {
		t.Errorf("conversion = %v, %v, %v", funnel[0].Conversion, funnel[1].Conversion, funnel[2].Conversion)
	}
	if funnel[2].Overall != 0.2 {
		t.Errorf("overall = %v, want 0.2", funnel[2].Overall)
	}

	empty := model.FunnelFromLevels(steps, nil)
	if empty[0].Users != 0 || empty[1].Conversion != 0 {
		t.Errorf("an empty funnel = %+v", empty)
	}
}
