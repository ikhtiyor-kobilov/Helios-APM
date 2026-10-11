package model

import "time"

// Infrastructure: the machines and containers under the services.
//
// Everything else in HELIOS is measured from the requests a service served.
// This is measured from what the hosts and the container runtime report about
// themselves — the Collector's hostmetrics and docker_stats receivers — and it
// answers the question the request view cannot: is this service slow because
// of its code, or because the box under it is full?
//
// Utilisations are fractions, 0..1, read the way the investigation reads them:
// a host's CPU as the complement of idle, a container's CPU against its own
// limit, memory as the "used" state. Zero means nothing reported one, and the
// console shows a dash rather than an idle machine.

// Host is one machine.
type Host struct {
	Name     string    `json:"name"`
	CPU      float64   `json:"cpu,omitempty"`
	Memory   float64   `json:"memory,omitempty"`
	Disk     float64   `json:"disk,omitempty"`
	LastSeen time.Time `json:"last_seen"`
	// Services are what reported metrics from this host, so a full host is
	// one click from what it is starving.
	Services []string `json:"services,omitempty"`
	// Saturated is the investigation's own test: any resource past 85%.
	Saturated bool        `json:"saturated"`
	Series    []HostPoint `json:"series,omitempty"`
}

// HostPoint is one bucket of a host's CPU and memory.
type HostPoint struct {
	Timestamp time.Time `json:"timestamp"`
	CPU       float64   `json:"cpu"`
	Memory    float64   `json:"memory"`
}

// Container is one container, under the service name the runtime gave it.
type Container struct {
	Service string  `json:"service"`
	Name    string  `json:"name,omitempty"`
	Image   string  `json:"image,omitempty"`
	Host    string  `json:"host,omitempty"`
	CPU     float64 `json:"cpu,omitempty"`
	Memory  float64 `json:"memory,omitempty"`
	// CPUThrottled is the share of scheduling periods the container spent at
	// its CPU quota: the saturation a host-level CPU number cannot show.
	CPUThrottled float64   `json:"cpu_throttled,omitempty"`
	Saturated    bool      `json:"saturated"`
	LastSeen     time.Time `json:"last_seen"`
}

// Infrastructure is the whole answer for one window.
type Infrastructure struct {
	Range       TimeRange   `json:"range"`
	StepSeconds int         `json:"step_seconds"`
	Hosts       []Host      `json:"hosts"`
	Containers  []Container `json:"containers"`
}

// InfrastructureFilter selects the window. Scoped like every read: the rows
// are filtered on the service that reported them.
type InfrastructureFilter struct {
	Range           TimeRange
	Environment     string
	Step            time.Duration
	AllowedServices []string
}
