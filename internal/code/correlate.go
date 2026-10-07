package code

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

// Correlation: where runtime evidence, the Git history and the static findings
// are put against each other.
//
// The rule the whole file is built around is section 25 of the product spec:
// *do not declare the changed line the root cause unless runtime evidence
// supports it*. A diff always looks suspicious after an incident — that is
// hindsight, not analysis — so every conclusion here is graded by how much
// measured evidence stands behind it, and a conclusion with none is graded
// away rather than softened with a hedge.

// Confidence is how much a combined diagnosis is worth.
type Confidence string

const (
	ConfidenceLow    Confidence = "low"
	ConfidenceMedium Confidence = "medium"
	ConfidenceHigh   Confidence = "high"
)

// Diagnosis is one location with everything known about it: what the code says
// statically, what the runtime measured, and whether it just changed.
type Diagnosis struct {
	File     string `json:"file"`
	Line     int    `json:"line"`
	Function string `json:"function,omitempty"`

	Confidence Confidence `json:"confidence"`
	Score      float64    `json:"score"`

	Static  []Finding `json:"static,omitempty"`
	Runtime *Hotspot  `json:"runtime,omitempty"`
	Changed bool      `json:"changed_in_deployment"`

	Evidence []string `json:"evidence"`
	Summary  string   `json:"summary"`
}

// Combine intersects static findings, runtime hotspots and the deployment's
// diff, in the shape section 28 of the product spec asks for.
//
// A static finding on its own never reaches high confidence, however alarming
// the pattern is. That is the point: the repository is full of theoretical
// risks, and the ones worth a developer's night are the ones the runtime is
// already paying for.
func Combine(hotspots []Hotspot, findings []Finding, hunks []Hunk) []Diagnosis {
	byLocation := map[string]*Diagnosis{}
	order := []string{}
	get := func(file string, line int, function string) *Diagnosis {
		key := locationKey(file, line)
		if existing, ok := byLocation[key]; ok {
			return existing
		}
		diagnosis := &Diagnosis{File: file, Line: line, Function: function, Evidence: []string{}}
		byLocation[key] = diagnosis
		order = append(order, key)
		return diagnosis
	}

	for i := range hotspots {
		hotspot := hotspots[i]
		diagnosis := get(hotspot.File, hotspot.Line, hotspot.Function)
		diagnosis.Runtime = &hotspots[i]
		diagnosis.Evidence = append(diagnosis.Evidence, fmt.Sprintf("runtime: %s", hotspot.Explanation))
	}
	for _, finding := range findings {
		diagnosis := get(finding.File, finding.Line, finding.Function)
		diagnosis.Static = append(diagnosis.Static, finding)
		diagnosis.Evidence = append(diagnosis.Evidence, fmt.Sprintf("static: %s (%s)", finding.Rule, finding.RuleID))
	}
	for _, hunk := range hunks {
		for _, key := range order {
			diagnosis := byLocation[key]
			if diagnosis.File == hunk.File && (diagnosis.Line == 0 || hunk.Covers(diagnosis.Line)) {
				diagnosis.Changed = true
			}
		}
	}

	out := make([]Diagnosis, 0, len(order))
	for _, key := range order {
		diagnosis := byLocation[key]
		diagnosis.Score, diagnosis.Confidence = gradeDiagnosis(*diagnosis)
		diagnosis.Summary = summarizeDiagnosis(*diagnosis)
		if diagnosis.Changed {
			diagnosis.Evidence = append(diagnosis.Evidence, "git: changed in the deployment under investigation")
		}
		out = append(out, *diagnosis)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	return out
}

func gradeDiagnosis(diagnosis Diagnosis) (float64, Confidence) {
	score := 0.0
	if diagnosis.Runtime != nil {
		score += diagnosis.Runtime.Score * 0.6
	}
	for _, finding := range diagnosis.Static {
		switch finding.Severity {
		case SeverityCritical:
			score += 20
		case SeverityHigh:
			score += 15
		case SeverityMedium:
			score += 8
		default:
			score += 3
		}
	}
	if diagnosis.Changed {
		score += 20
	}
	score = round1(math.Min(score, 100))

	// Confidence is about *which kinds* of evidence agree, not about the
	// number: three static findings on a location nothing executes are still
	// three guesses.
	runtime := diagnosis.Runtime != nil && diagnosis.Runtime.Score > 0
	static := len(diagnosis.Static) > 0
	switch {
	case runtime && static && diagnosis.Changed:
		return score, ConfidenceHigh
	case runtime && (static || diagnosis.Changed):
		return score, ConfidenceMedium
	default:
		return score, ConfidenceLow
	}
}

func summarizeDiagnosis(diagnosis Diagnosis) string {
	location := diagnosis.File
	if diagnosis.Line > 0 {
		location = fmt.Sprintf("%s:%d", diagnosis.File, diagnosis.Line)
	}
	switch diagnosis.Confidence {
	case ConfidenceHigh:
		return fmt.Sprintf("%s is failing at runtime, breaks %d static rule(s), and changed in this deployment",
			location, len(diagnosis.Static))
	case ConfidenceMedium:
		if len(diagnosis.Static) > 0 {
			return fmt.Sprintf("%s is failing at runtime and matches %s", location, diagnosis.Static[0].Rule)
		}
		return fmt.Sprintf("%s is failing at runtime and changed in this deployment", location)
	default:
		if diagnosis.Runtime != nil && diagnosis.Runtime.Score > 0 {
			return fmt.Sprintf("%s is runtime-active", location)
		}
		return fmt.Sprintf("%s matches a static rule, with no runtime evidence behind it", location)
	}
}

// Measurement is one number in a proof, with its unit, so nothing has to be
// inferred from a bare float on the way to a screen.
type Measurement struct {
	Label string  `json:"label"`
	Value float64 `json:"value"`
	Unit  string  `json:"unit,omitempty"`
}

// ProofInput is the measured evidence behind one location.
type ProofInput struct {
	File     string
	Line     int
	Function string

	Executions int
	Failures   int
	Timeouts   int
	// LocalTimeoutMS is the timeout configured in the code at this location,
	// when the parser could see one. Zero means none was found, which is
	// itself the finding.
	LocalTimeoutMS float64
	// DependencyP99MS is the measured p99 of what this location calls.
	DependencyP99MS float64
	// FailedTraceShare is the share of failed traces in the incident window
	// that contain this location, 0..1.
	FailedTraceShare float64
}

// Proof is the "prove why this is a problem" answer: measured numbers and a
// conclusion that follows from them.
type Proof struct {
	File     string `json:"file"`
	Line     int    `json:"line"`
	Function string `json:"function,omitempty"`

	Measurements []Measurement `json:"measurements"`
	FailureRate  float64       `json:"failure_rate"`
	// LocalTimeoutMS is the budget the conclusion was argued against, repeated
	// here because the caller may not have supplied it: an unset one is filled
	// from the indexed source, and a reader of the proof has to be able to see
	// which number the argument used.
	LocalTimeoutMS float64 `json:"local_timeout_ms,omitempty"`
	Conclusion     string  `json:"conclusion"`
	// Proven is false when the numbers do not support a conclusion. An
	// investigation tool that always concludes something is a tool nobody
	// checks.
	Proven bool `json:"proven"`
}

// Prove turns measured evidence at a location into a stated conclusion.
func Prove(input ProofInput) Proof {
	proof := Proof{
		File: input.File, Line: input.Line, Function: input.Function,
		LocalTimeoutMS: input.LocalTimeoutMS,
	}
	if input.Executions > 0 {
		proof.FailureRate = round1(float64(input.Failures) / float64(input.Executions) * 100)
	}
	proof.Measurements = []Measurement{
		{Label: "executions", Value: float64(input.Executions)},
		{Label: "failures", Value: float64(input.Failures)},
	}
	if input.Timeouts > 0 {
		proof.Measurements = append(proof.Measurements, Measurement{Label: "timeout failures", Value: float64(input.Timeouts)})
	}
	if input.LocalTimeoutMS > 0 {
		proof.Measurements = append(proof.Measurements, Measurement{Label: "local timeout", Value: input.LocalTimeoutMS, Unit: "ms"})
	}
	if input.DependencyP99MS > 0 {
		proof.Measurements = append(proof.Measurements, Measurement{Label: "dependency p99", Value: input.DependencyP99MS, Unit: "ms"})
	}
	if input.FailedTraceShare > 0 {
		proof.Measurements = append(proof.Measurements, Measurement{
			Label: "failed traces containing this location", Value: round1(input.FailedTraceShare * 100), Unit: "%"})
	}
	proof.Measurements = append(proof.Measurements, Measurement{Label: "failure rate", Value: proof.FailureRate, Unit: "%"})

	switch {
	case input.Executions == 0:
		proof.Conclusion = "nothing executed this location in the window, so there is nothing to prove"
	case input.LocalTimeoutMS > 0 && input.DependencyP99MS > input.LocalTimeoutMS:
		proof.Proven = true
		proof.Conclusion = fmt.Sprintf(
			"the dependency's p99 of %.0fms exceeds the local timeout of %.0fms, and %.1f%% of executions here failed",
			input.DependencyP99MS, input.LocalTimeoutMS, proof.FailureRate)
	case input.LocalTimeoutMS == 0 && input.Timeouts > 0:
		proof.Proven = true
		proof.Conclusion = fmt.Sprintf(
			"%d executions timed out at a location with no timeout configured in code, so the wait was bounded only by the caller giving up",
			input.Timeouts)
	case proof.FailureRate >= 5 && input.FailedTraceShare >= 0.5:
		proof.Proven = true
		proof.Conclusion = fmt.Sprintf(
			"%.1f%% of executions here failed, and this location appears in %.0f%% of the window's failed traces",
			proof.FailureRate, input.FailedTraceShare*100)
	case proof.FailureRate > 0:
		proof.Conclusion = fmt.Sprintf(
			"%.1f%% of executions here failed, which is not enough on its own to call this the cause",
			proof.FailureRate)
	default:
		proof.Conclusion = "this location executed without failures in the window"
	}
	return proof
}

// PathStep is one hop of a code path, with its own suspicion score.
type PathStep struct {
	Symbol   string  `json:"symbol"`
	File     string  `json:"file"`
	Line     int     `json:"line"`
	Score    float64 `json:"score"`
	Grade    string  `json:"grade"`
	Position int     `json:"position"`
}

// CodePath reconstructs endpoint → controller → service → repository →
// dependency and scores each hop, so the console can mark the most suspicious
// step rather than the first or the last.
func CodePath(lookup *Lookup, route Route, hotspots []Hotspot) []PathStep {
	if lookup == nil {
		return nil
	}
	steps := []PathStep{}
	appendStep := func(symbol, file string, line int) {
		score, grade := scoreLocation(file, line, symbol, hotspots)
		steps = append(steps, PathStep{
			Symbol: symbol, File: file, Line: line, Score: score, Grade: grade, Position: len(steps),
		})
	}
	if route.Handler != "" {
		appendStep(route.Handler, route.File, route.Line)
	}
	for _, symbol := range lookup.CallPath(route.Handler, 6) {
		appendStep(symbol.Qualified(), symbol.File, symbol.StartLine)
	}
	return steps
}

// scoreLocation finds the hotspot score covering a symbol.
//
// By symbol when the hotspot names one, and by file otherwise: a hotspot's
// line comes from runtime metadata that points into a function body, while a
// path step points at the declaration, and comparing the two by line would
// match nothing.
func scoreLocation(file string, line int, symbol string, hotspots []Hotspot) (float64, string) {
	best := 0.0
	for _, hotspot := range hotspots {
		switch {
		case symbol != "" && (hotspot.Symbol == symbol || hotspot.Function == symbol ||
			strings.HasSuffix(symbol, "."+hotspot.Function)):
		case hotspot.File == file && (hotspot.Line == 0 || line == 0 || hotspot.Line >= line):
		default:
			continue
		}
		if hotspot.Score > best {
			best = hotspot.Score
		}
	}
	return best, grade(best)
}
