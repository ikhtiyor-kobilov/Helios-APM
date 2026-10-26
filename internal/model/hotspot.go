package model

// Hotspot is one place inside a service that stands out from the rest of it:
// a node slower or failing more than its peers, or a request that got worse
// than its own history.
//
// It answers the two questions a service-level root cause leaves open —
// "which pod?" and "which endpoint?" — because the fix for a single bad
// node (drain it) and the fix for a single bad endpoint (find the change in
// that handler) are different from the fix for a whole service.
type Hotspot struct {
	Kind    string           `json:"kind"`
	Service string           `json:"service"`
	Name    string           `json:"name"`
	Level   TransactionLevel `json:"level"`

	Calls     uint64  `json:"calls"`
	ErrorRate float64 `json:"error_rate"`
	P95NS     uint64  `json:"p95_ns"`
	// The reference is the node's peers (their median p95, their pooled error
	// rate) or the request's window before.
	ReferenceP95NS     uint64  `json:"reference_p95_ns,omitempty"`
	ReferenceErrorRate float64 `json:"reference_error_rate,omitempty"`
	// CPUPeak is the node's own, when its runtime reports one.
	CPUPeak float64             `json:"cpu_peak,omitempty"`
	Reasons []TransactionReason `json:"reasons,omitempty"`

	Summary       string  `json:"summary"`
	SummaryPhrase *Phrase `json:"summary_phrase,omitempty"`
}

// Hotspot kinds.
const (
	HotspotInstance    = "instance"
	HotspotTransaction = "transaction"
)
