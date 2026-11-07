package model

import "time"

// Resources: what each service holds of the machine, why, and what to change.
//
// Every language has a container or a process, so that layer is the one all of
// them share: how much, against what limit. A runtime that reports its heap adds
// the layer that says why, and the two are read together — a JVM at 95% of its
// container and a floor of 300 MB is not short of memory, it was given more than
// it needs and kept it. What a service does not report is said rather than
// guessed at, which is what Depth is for.

// ResourceFilter selects the window. Scoped like every read.
type ResourceFilter struct {
	Range           TimeRange
	Environment     string
	Step            time.Duration
	AllowedServices []string
}

// ContainerFootprint is what the container runtime says about one container.
type ContainerFootprint struct {
	ID              string  `json:"id"`
	Name            string  `json:"name,omitempty"`
	Host            string  `json:"host,omitempty"`
	MemoryPeakBytes float64 `json:"memory_peak_bytes"`
	// MemoryLimitBytes is zero when the container has no limit of its own.
	// Docker then reports the host's memory as the limit, which is not one.
	MemoryLimitBytes float64 `json:"memory_limit_bytes,omitempty"`
	// Unlimited is set when that was seen: the limit reported is the host's.
	Unlimited     bool    `json:"unlimited,omitempty"`
	CPUMeanCores  float64 `json:"cpu_mean_cores,omitempty"`
	CPUPeakCores  float64 `json:"cpu_peak_cores,omitempty"`
	CPULimitCores float64 `json:"cpu_limit_cores,omitempty"`
	// CPUThrottled is the share of scheduling periods spent at the CPU quota.
	CPUThrottled float64 `json:"cpu_throttled,omitempty"`
	// Floors are the lowest memory per bucket: for a language with no heap
	// metric, the only way to tell memory that returns from memory that stays.
	Floors []HeapFloor `json:"floors,omitempty"`
}

// ProcessFootprint is what one process's runtime says about itself.
type ProcessFootprint struct {
	Instance  string            `json:"instance"`
	Resources InstanceResources `json:"resources"`
	Heap      *HeapSeries       `json:"heap,omitempty"`
}

// ServiceFootprint is everything read about one service, before any judgement.
type ServiceFootprint struct {
	Service string
	// Language is the OpenTelemetry SDK's telemetry.sdk.language; empty for a
	// container that sends no telemetry of its own, such as a database.
	Language   string
	Containers []ContainerFootprint
	Processes  []ProcessFootprint
}

// ResourceDepth is how far into a service the telemetry reaches.
type ResourceDepth string

const (
	// DepthRuntime: the runtime reports its heap, so the cause can be named.
	DepthRuntime ResourceDepth = "runtime"
	// DepthContainer: only the outside is visible: how much, not why.
	DepthContainer ResourceDepth = "container"
)

// Finding severities, most urgent first.
const (
	FindingCritical = "critical"
	FindingWarning  = "warning"
	FindingInfo     = "info"
)

// ResourceFinding is one thing wrong with a service's use of its machine: what
// was seen, in numbers, and the change that would answer it.
type ResourceFinding struct {
	Code     string `json:"code"`
	Severity string `json:"severity"`
	// Subject is the instance or container it is about.
	Subject string `json:"subject,omitempty"`
	// Others is how many more replicas the same was found on: forty pods with
	// one oversized heap are one thing to change, not forty lines to read.
	Others        int     `json:"others,omitempty"`
	Summary       string  `json:"summary"`
	SummaryPhrase *Phrase `json:"summary_phrase,omitempty"`
	Fix           string  `json:"fix"`
	FixPhrase     *Phrase `json:"fix_phrase,omitempty"`
	// SavingBytes is the memory the fix would hand back, where it would.
	SavingBytes float64 `json:"saving_bytes,omitempty"`
}

// ServiceResources is one service's row: the totals and the findings.
type ServiceResources struct {
	Service  string        `json:"service"`
	Language string        `json:"language,omitempty"`
	Depth    ResourceDepth `json:"depth"`
	Replicas int           `json:"replicas"`
	// MemoryBytes is the peak across replicas added up; the limit likewise,
	// zero unless every replica has one.
	MemoryBytes      float64              `json:"memory_bytes"`
	MemoryLimitBytes float64              `json:"memory_limit_bytes,omitempty"`
	CPUCores         float64              `json:"cpu_cores,omitempty"`
	Containers       []ContainerFootprint `json:"containers,omitempty"`
	Processes        []ProcessFootprint   `json:"processes,omitempty"`
	Findings         []ResourceFinding    `json:"findings"`
}
