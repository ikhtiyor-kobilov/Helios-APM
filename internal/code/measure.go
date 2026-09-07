package code

import (
	"context"
	"errors"
	"sort"
	"time"
)

// The runtime side of code intelligence.
//
// Phase 20 built the index and everything that reasons over it, but nothing
// fed it measurements: `Hotspots` scored whatever a caller passed in, and no
// caller existed, so the hotspot table stayed empty forever and `Prove` had
// nothing to prove with. This file is the missing half — the queries the
// telemetry store must answer, and the two service entry points that turn
// their answers into the hotspot list and the "prove why this is a problem"
// panel section 29 of the product spec asks for.
//
// The interface lives here rather than in the storage package for the usual
// reason: this package still imports nothing from the rest of HELIOS, which is
// what keeps its logic testable without a database.

// ErrNoRuntime is returned when code intelligence has no telemetry store
// behind it. It is deliberately not an empty result: "nothing measured this
// code" and "nothing can measure this code" are different facts, and only one
// of them means the operator should look at their instrumentation.
var ErrNoRuntime = errors.New("code intelligence has no telemetry store")

// RuntimeQuery asks what source locations one service executed over a window.
type RuntimeQuery struct {
	Service     string
	Environment string
	From        time.Time
	To          time.Time
	// Limit bounds the returned locations. A hot service has thousands and
	// nobody reads past the first few dozen.
	Limit int
	// AllowedServices is the caller's scope, passed straight through: nil is
	// unrestricted, empty matches nothing.
	AllowedServices []string
}

// ProofQuery asks for the measurements behind one source location.
type ProofQuery struct {
	Service     string
	Environment string
	File        string
	Line        int
	Function    string
	From        time.Time
	To          time.Time

	AllowedServices []string
}

// Runtime is the telemetry the code layer needs. Satisfied by the ClickHouse
// query layer; faked in tests.
type Runtime interface {
	CodeLocations(ctx context.Context, query RuntimeQuery) ([]LocationStats, error)
	CodeProof(ctx context.Context, query ProofQuery) (ProofInput, error)
}

// AnalyzeRequest asks for a window of one service's code behaviour.
type AnalyzeRequest struct {
	Service      string `json:"service"`
	RepositoryID int64  `json:"repository_id,omitempty"`
	Environment  string `json:"environment,omitempty"`

	From time.Time `json:"from"`
	To   time.Time `json:"to"`

	// SinceCommit brings the deployment into the answer: the hunks between it
	// and the indexed commit mark which diagnoses changed. Empty leaves every
	// diagnosis unchanged, which is the honest default — an unknown diff must
	// not read as "nothing changed here".
	SinceCommit string `json:"since_commit,omitempty"`

	Limit           int      `json:"limit,omitempty"`
	AllowedServices []string `json:"-"`
}

// Analysis is the fused answer: what ran, what it cost, and what the code says
// about the places it cost the most.
type Analysis struct {
	Repository Repository `json:"repository"`
	Service    string     `json:"service"`
	From       time.Time  `json:"from"`
	To         time.Time  `json:"to"`

	Hotspots  []Hotspot   `json:"hotspots"`
	Diagnoses []Diagnosis `json:"diagnoses"`
}

// defaultLocationLimit bounds a hotspot scan. Two hundred locations is far
// more than a console renders and small enough that the fusion below stays a
// handful of map lookups.
const defaultLocationLimit = 200

// Analyze measures a service's source locations over a window, scores them,
// and intersects them with the static findings and the deployment's diff.
//
// It is the caller of ScoreHotspots that phase 20 lacked. The window is stored
// on the way through, so the hotspot endpoint and the incident view read the
// same numbers rather than each recomputing them from a different window.
func (s *Service) Analyze(ctx context.Context, request AnalyzeRequest) (Analysis, error) {
	if s.runtime == nil {
		return Analysis{}, ErrNoRuntime
	}
	repo, err := s.resolveRepository(ctx, request.RepositoryID, request.Service)
	if err != nil {
		return Analysis{}, err
	}
	limit := request.Limit
	if limit <= 0 {
		limit = defaultLocationLimit
	}

	stats, err := s.runtime.CodeLocations(ctx, RuntimeQuery{
		Service: request.Service, Environment: request.Environment,
		From: request.From, To: request.To, Limit: limit,
		AllowedServices: request.AllowedServices,
	})
	if err != nil {
		return Analysis{}, err
	}
	analysis := Analysis{
		Repository: repo, Service: request.Service,
		From: request.From, To: request.To,
		Hotspots: []Hotspot{}, Diagnoses: []Diagnosis{},
	}
	if len(stats) == 0 {
		// Nothing carried code attributes in this window. That is an empty
		// answer, not a failure: the console says so, and says why.
		return analysis, nil
	}

	hotspots, err := s.ScoreHotspots(ctx, repo.ID, request.Service, request.From, request.To, stats)
	if err != nil {
		return analysis, err
	}
	analysis.Hotspots = hotspots

	findings, err := s.store.ListFindings(ctx, FindingFilter{RepositoryID: repo.ID})
	if err != nil {
		return analysis, err
	}
	analysis.Diagnoses = Combine(hotspots, findingsInFiles(findings, hotspots), s.deploymentHunks(ctx, repo, request.SinceCommit))
	return analysis, nil
}

// findingsInFiles narrows the repository's findings to the files the runtime
// actually touched.
//
// Every finding would drown the answer: a healthy repository holds hundreds,
// and Combine would emit a static-only diagnosis for each one. Narrowing by
// file rather than by line is deliberate — a missing timeout three lines above
// the measured call is the same defect, and dropping it would hide the very
// intersection this function exists to find.
func findingsInFiles(findings []Finding, hotspots []Hotspot) []Finding {
	if len(findings) == 0 || len(hotspots) == 0 {
		return nil
	}
	hot := make(map[string]bool, len(hotspots))
	for _, hotspot := range hotspots {
		hot[hotspot.File] = true
	}
	kept := make([]Finding, 0, len(findings))
	for _, finding := range findings {
		if hot[finding.File] {
			kept = append(kept, finding)
		}
	}
	return kept
}

// deploymentHunks returns the diff between a deployed commit and the indexed
// one, and nothing at all when it cannot be read.
//
// A failure here is not an analysis failure: an unreachable clone, a shallow
// history or a commit that never made it to the indexed branch all end the
// same way — the diagnoses simply do not claim anything about what changed.
func (s *Service) deploymentHunks(ctx context.Context, repo Repository, since string) []Hunk {
	if since == "" || repo.IndexedCommit == "" || since == repo.IndexedCommit {
		return nil
	}
	hunks, err := s.git(repo).Diff(ctx, since, repo.IndexedCommit)
	if err != nil {
		return nil
	}
	return hunks
}

// ProveRequest asks for the measured case against one location.
type ProveRequest struct {
	Service      string `json:"service"`
	RepositoryID int64  `json:"repository_id,omitempty"`
	Environment  string `json:"environment,omitempty"`

	File     string `json:"file"`
	Line     int    `json:"line"`
	Function string `json:"function,omitempty"`

	// LocalTimeoutMS is the timeout configured at this call, when the caller
	// knows it. Left unset, it is read from the indexed source, which records
	// a budget only where the source states its unit; a number that was
	// guessed rather than read would put a fabrication at the centre of an
	// argument that is supposed to be entirely measured.
	LocalTimeoutMS float64 `json:"local_timeout_ms,omitempty"`

	From time.Time `json:"from"`
	To   time.Time `json:"to"`

	AllowedServices []string `json:"-"`
}

// ProveLocation answers "prove why this is a problem" from measurements alone.
//
// Everything in the returned proof was counted in the telemetry store except
// the function name, which comes from the symbol index because a line number
// on its own is not something a developer can read.
func (s *Service) ProveLocation(ctx context.Context, request ProveRequest) (Proof, error) {
	if s.runtime == nil {
		return Proof{}, ErrNoRuntime
	}
	repo, err := s.resolveRepository(ctx, request.RepositoryID, request.Service)
	if err != nil {
		return Proof{}, err
	}
	input, err := s.runtime.CodeProof(ctx, ProofQuery{
		Service: request.Service, Environment: request.Environment,
		File: request.File, Line: request.Line, Function: request.Function,
		From: request.From, To: request.To, AllowedServices: request.AllowedServices,
	})
	if err != nil {
		return Proof{}, err
	}
	input.File, input.Line = request.File, request.Line
	input.LocalTimeoutMS = request.LocalTimeoutMS
	if input.Function == "" {
		input.Function = request.Function
	}
	if input.Function == "" || input.LocalTimeoutMS == 0 {
		if lookup, err := s.Lookup(ctx, repo); err == nil {
			if input.Function == "" {
				if symbol, ok := lookup.SymbolAt(request.File, request.Line); ok {
					input.Function = symbol.Name
				}
			}
			// The caller usually does not know the budget — a console user
			// clicking a hotspot certainly does not — and the index does, when
			// the source states it. Read rather than asked for: a proof whose
			// strongest measurement depends on the client remembering to send
			// it is a proof that is usually weaker than the evidence allows.
			if input.LocalTimeoutMS == 0 {
				if ms, ok := lookup.BudgetAt(request.File, request.Line); ok {
					input.LocalTimeoutMS = ms
				}
			}
		}
	}
	return Prove(input), nil
}

// ProvenHotspots proves the top locations of an analysis in one pass, so the
// incident view can show the argument beside the ranking rather than making
// the operator click every row to find the one that holds up.
func (s *Service) ProvenHotspots(ctx context.Context, request AnalyzeRequest, hotspots []Hotspot, top int) []Proof {
	if s.runtime == nil || top <= 0 {
		return nil
	}
	sorted := append([]Hotspot(nil), hotspots...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Score > sorted[j].Score })
	if len(sorted) > top {
		sorted = sorted[:top]
	}
	proofs := make([]Proof, 0, len(sorted))
	for _, hotspot := range sorted {
		proof, err := s.ProveLocation(ctx, ProveRequest{
			Service: request.Service, RepositoryID: request.RepositoryID,
			Environment: request.Environment, File: hotspot.File, Line: hotspot.Line,
			Function: hotspot.Function, From: request.From, To: request.To,
			AllowedServices: request.AllowedServices,
		})
		if err != nil {
			// One location that cannot be proved does not invalidate the rest;
			// the row simply arrives without its argument.
			continue
		}
		proofs = append(proofs, proof)
	}
	return proofs
}
