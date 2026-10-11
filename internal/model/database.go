package model

// Databases: what the estate asks of its databases, statement by statement.
//
// The backends page ranks every dependency by the time the estate waits on
// it. This view is the database half of that, taken one level further down:
// which statements the time goes to, how many times one request makes each
// of them, and which of them changed against the window before — slower,
// amplified (more calls per request, the N+1 signature), newly failing, or new.
// The judgement is the investigation's (causal.GradeStatements), so a
// statement this page calls amplified is the same statement an incident's
// root cause names.

// DatabaseStatement is one statement shape from one service to one database.
type DatabaseStatement struct {
	StatementShift
	// CallsPerRequest is calls over the distinct traces that made them: forty
	// means a loop, whatever the total.
	CallsPerRequest float64 `json:"calls_per_request"`
	ErrorRate       float64 `json:"error_rate"`
	// Verdicts are what moved against the window before; empty when nothing
	// did or there was too little traffic to say.
	Verdicts     []StatementVerdict `json:"verdicts,omitempty"`
	LatencyRatio float64            `json:"latency_ratio,omitempty"`
	CallsRatio   float64            `json:"calls_ratio,omitempty"`
	Summary      string             `json:"summary,omitempty"`
}

// Database is one database the estate calls, with its connection pool where
// the database's own metrics say how full it is.
type Database struct {
	Backend
	// PoolUtilisation is the peak share of the server's connection limit in
	// use, from the database's own metrics. Zero means nothing reported it.
	PoolUtilisation float64 `json:"pool_utilisation,omitempty"`
	Saturated       bool    `json:"saturated"`
}

// Databases is the whole answer for one window.
type Databases struct {
	Range      TimeRange           `json:"range"`
	Baseline   TimeRange           `json:"baseline"`
	Databases  []Database          `json:"databases"`
	Statements []DatabaseStatement `json:"statements"`
}

// NewDatabaseStatements pairs every statement with what moved about it.
// findings are the graded subset of shifts; a statement absent from them is
// listed without verdicts rather than left out, because the costliest
// statement in a window is worth seeing whether or not it changed.
func NewDatabaseStatements(shifts []StatementShift, findings []StatementFinding) []DatabaseStatement {
	type key struct{ service, dependency, statement string }
	graded := make(map[key]StatementFinding, len(findings))
	for _, f := range findings {
		graded[key{f.Service, f.Dependency, f.Statement}] = f
	}
	out := make([]DatabaseStatement, 0, len(shifts))
	for _, s := range shifts {
		row := DatabaseStatement{StatementShift: s, ErrorRate: ErrorRatio(s.Errors, s.Calls)}
		if s.Traces > 0 {
			row.CallsPerRequest = float64(s.Calls) / float64(s.Traces)
		}
		if f, ok := graded[key{s.Service, s.Dependency, s.Statement}]; ok {
			row.Verdicts, row.LatencyRatio, row.CallsRatio, row.Summary = f.Verdicts, f.LatencyRatio, f.CallsRatio, f.Summary
		}
		out = append(out, row)
	}
	return out
}
