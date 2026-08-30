package chaos

import (
	"testing"
	"time"
)

func TestProfile_ZeroValueInjectsNothing(t *testing.T) {
	if !(Profile{}).IsZero() {
		t.Error("the zero profile is not reported as zero")
	}
	if got := NewInjector().Decide(); got != (Decision{}) {
		t.Errorf("Decide with no profile = %+v, want the zero decision", got)
	}
}

func TestProfile_ValidateRejectsImpossibleProfiles(t *testing.T) {
	tests := map[string]Profile{
		"error rate above one":   {ErrorRate: 1.5},
		"negative error rate":    {ErrorRate: -0.1},
		"slow rate above one":    {SlowRate: 2},
		"negative latency":       {ExtraLatency: -time.Second},
		"jitter exceeds latency": {ExtraLatency: 10 * time.Millisecond, LatencyJitter: time.Second},
	}
	for name, p := range tests {
		t.Run(name, func(t *testing.T) {
			if err := p.Validate(); err == nil {
				t.Error("Validate accepted a profile that cannot be honoured")
			}
		})
	}
}

func TestInjector_SetRejectsInvalidProfiles(t *testing.T) {
	i := NewInjector()
	if err := i.Set(Profile{ErrorRate: 2}); err == nil {
		t.Fatal("Set accepted an invalid profile")
	}
	if !i.Profile().IsZero() {
		t.Error("an invalid profile was stored anyway")
	}
}

func TestInjector_UnavailableShortCircuits(t *testing.T) {
	i := NewInjector()
	if err := i.Set(Profile{Unavailable: true, ExtraLatency: time.Hour}); err != nil {
		t.Fatal(err)
	}

	got := i.Decide()
	if !got.Unavailable {
		t.Error("Unavailable profile did not produce an unavailable decision")
	}
	if got.Delay != 0 {
		t.Errorf("Delay = %v; an unavailable service should not also sleep", got.Delay)
	}
}

func TestInjector_ErrorRateOneAlwaysFails(t *testing.T) {
	i := NewInjector()
	if err := i.Set(Profile{ErrorRate: 1}); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 50; n++ {
		if !i.Decide().Fail {
			t.Fatal("a profile with ErrorRate 1 let a request through")
		}
	}
}

func TestInjector_LatencyWithoutSlowRateAppliesToEveryRequest(t *testing.T) {
	i := NewInjector()
	if err := i.Set(Profile{ExtraLatency: 50 * time.Millisecond}); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 50; n++ {
		if i.Decide().Delay != 50*time.Millisecond {
			t.Fatal("a latency profile with no SlowRate skipped a request")
		}
	}
}

func TestInjector_JitterStaysNonNegative(t *testing.T) {
	i := NewInjector()
	if err := i.Set(Profile{ExtraLatency: 100 * time.Millisecond, LatencyJitter: 100 * time.Millisecond}); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 500; n++ {
		if d := i.Decide().Delay; d < 0 {
			t.Fatalf("Delay = %v; a negative sleep would panic", d)
		}
	}
}

func TestInjector_ClearRemovesInjection(t *testing.T) {
	i := NewInjector()
	if err := i.Set(Profile{ErrorRate: 1}); err != nil {
		t.Fatal(err)
	}
	i.Clear()

	if !i.Profile().IsZero() {
		t.Error("Clear left a profile behind")
	}
	if i.Decide().Fail {
		t.Error("Clear did not stop failures")
	}
}

func TestInjector_ConcurrentSetAndDecideAreSafe(t *testing.T) {
	i := NewInjector()
	done := make(chan struct{})

	go func() {
		defer close(done)
		for n := 0; n < 500; n++ {
			_ = i.Set(Profile{ErrorRate: 0.5, ExtraLatency: time.Millisecond})
		}
	}()
	for n := 0; n < 500; n++ {
		i.Decide()
	}
	<-done
}
