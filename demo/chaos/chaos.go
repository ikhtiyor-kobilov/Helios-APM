// Package chaos injects controlled failure into the demo services.
//
// A monitoring product is only convincing against something that actually
// breaks. These profiles are the scripted incidents the console demonstrates
// root-cause analysis on.
package chaos

import (
	"fmt"
	"math/rand"
	"sync"
	"time"
)

// Profile describes the failure a service should inject.
//
// The zero value injects nothing, so a service with no chaos configured behaves
// normally without any special-casing.
type Profile struct {
	// ErrorRate is the fraction of requests that fail, 0 to 1.
	ErrorRate float64 `json:"error_rate"`
	// ExtraLatency is added to every request.
	ExtraLatency time.Duration `json:"extra_latency"`
	// LatencyJitter randomises the added latency by up to this much.
	LatencyJitter time.Duration `json:"latency_jitter"`
	// SlowRate is the fraction of requests that get ExtraLatency at all. Zero
	// means every request, so a profile that sets only ExtraLatency still
	// slows everything down.
	SlowRate float64 `json:"slow_rate"`
	// Unavailable refuses every request. Used for cascade scenarios.
	Unavailable bool `json:"unavailable"`
	// Version overrides the reported service version, so a scenario can look
	// like a deploy.
	Version string `json:"version,omitempty"`
}

// IsZero reports whether the profile injects nothing.
func (p Profile) IsZero() bool {
	return p.ErrorRate == 0 && p.ExtraLatency == 0 &&
		p.LatencyJitter == 0 && !p.Unavailable && p.Version == ""
}

// Validate rejects profiles that cannot be honoured.
func (p Profile) Validate() error {
	if p.ErrorRate < 0 || p.ErrorRate > 1 {
		return fmt.Errorf("error_rate must be between 0 and 1, got %v", p.ErrorRate)
	}
	if p.SlowRate < 0 || p.SlowRate > 1 {
		return fmt.Errorf("slow_rate must be between 0 and 1, got %v", p.SlowRate)
	}
	if p.ExtraLatency < 0 || p.LatencyJitter < 0 {
		return fmt.Errorf("latency must not be negative")
	}
	if p.LatencyJitter > p.ExtraLatency && p.ExtraLatency > 0 {
		return fmt.Errorf("latency_jitter %v exceeds extra_latency %v, which would allow negative delays",
			p.LatencyJitter, p.ExtraLatency)
	}
	return nil
}

// Injector applies a profile. It is safe for concurrent use: the HTTP handler
// that sets the profile races with every request that reads it.
type Injector struct {
	mu      sync.RWMutex
	profile Profile

	randMu sync.Mutex
	rand   *rand.Rand
}

func NewInjector() *Injector {
	return &Injector{rand: rand.New(rand.NewSource(time.Now().UnixNano()))}
}

// Set replaces the active profile.
func (i *Injector) Set(p Profile) error {
	if err := p.Validate(); err != nil {
		return err
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	i.profile = p
	return nil
}

// Profile returns the active profile.
func (i *Injector) Profile() Profile {
	i.mu.RLock()
	defer i.mu.RUnlock()
	return i.profile
}

// Clear removes all injection.
func (i *Injector) Clear() {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.profile = Profile{}
}

// Decision is what the injector wants a request to do.
type Decision struct {
	Delay       time.Duration
	Fail        bool
	Unavailable bool
}

// Decide rolls the dice for one request.
func (i *Injector) Decide() Decision {
	p := i.Profile()
	if p.IsZero() {
		return Decision{}
	}
	if p.Unavailable {
		return Decision{Unavailable: true}
	}

	var d Decision
	if p.ErrorRate > 0 && i.float64() < p.ErrorRate {
		d.Fail = true
	}
	if p.ExtraLatency > 0 && (p.SlowRate == 0 || i.float64() < p.SlowRate) {
		d.Delay = p.ExtraLatency
		if p.LatencyJitter > 0 {
			// Symmetric jitter, clamped by Validate so it cannot go negative.
			d.Delay += time.Duration(i.float64()*2*float64(p.LatencyJitter)) - p.LatencyJitter
		}
	}
	return d
}

func (i *Injector) float64() float64 {
	i.randMu.Lock()
	defer i.randMu.Unlock()
	return i.rand.Float64()
}
