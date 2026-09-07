package clickhouse

import (
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/code"
)

var codeWindow = struct{ from, to time.Time }{window.From, window.To}

func codeRuntimeCases() []code.RuntimeQuery {
	return []code.RuntimeQuery{
		{Service: "orders-api", From: codeWindow.from, To: codeWindow.to},
		{Service: "orders-api", Environment: "production", From: codeWindow.from, To: codeWindow.to, Limit: 50},
		{Service: "orders-api", From: codeWindow.from, To: codeWindow.to, AllowedServices: []string{"orders-api"}},
		{Service: "orders-api", From: codeWindow.from, To: codeWindow.to, AllowedServices: []string{}},
	}
}

func codeProofCases() []code.ProofQuery {
	return []code.ProofQuery{
		{Service: "orders-api", File: "internal/pay/client.go", Line: 184, From: codeWindow.from, To: codeWindow.to},
		{Service: "orders-api", File: "internal/pay/client.go", From: codeWindow.from, To: codeWindow.to},
		{
			Service: "orders-api", Environment: "production", File: "internal/pay/client.go",
			Line: 184, Function: "Charge", From: codeWindow.from, To: codeWindow.to,
			AllowedServices: []string{"orders-api"},
		},
		{Service: "orders-api", File: "internal/pay/client.go", Line: 184, From: codeWindow.from, To: codeWindow.to, AllowedServices: []string{}},
	}
}

func TestCodeBuilders_BindEveryPlaceholder(t *testing.T) {
	for _, q := range codeRuntimeCases() {
		sql, args := buildCodeLocationsQuery("helios", q)
		assertBindable(t, sql, args)
	}
	for _, q := range codeProofCases() {
		sql, args := buildCodeProofQuery("helios", q)
		assertBindable(t, sql, args)
		sql, args = buildCodeTraceShareQuery("helios", q)
		assertBindable(t, sql, args)
	}
}

func TestCodeBuilders_EmptyScopeMatchesNothing(t *testing.T) {
	scoped := code.RuntimeQuery{Service: "orders-api", From: codeWindow.from, To: codeWindow.to, AllowedServices: []string{}}
	sql, _ := buildCodeLocationsQuery("helios", scoped)
	if !strings.Contains(sql, "1 = 0") {
		t.Errorf("a caller scoped to no services can read every location:\n%s", sql)
	}
	proof := code.ProofQuery{Service: "orders-api", File: "a.go", From: codeWindow.from, To: codeWindow.to, AllowedServices: []string{}}
	for name, sql := range map[string]string{
		"proof": mustSQL(buildCodeProofQuery("helios", proof)),
		"share": mustSQL(buildCodeTraceShareQuery("helios", proof)),
	} {
		if !strings.Contains(sql, "1 = 0") {
			t.Errorf("%s ignores an empty scope:\n%s", name, sql)
		}
	}
}

// A span with no code attributes has no location, and grouping it in would
// produce one enormous hotspot at file "" that outranks every real one.
func TestCodeLocationsQuery_SkipsUninstrumentedSpans(t *testing.T) {
	sql, _ := buildCodeLocationsQuery("helios", codeRuntimeCases()[0])
	if !strings.Contains(sql, "!= ''") {
		t.Errorf("uninstrumented spans are not excluded:\n%s", sql)
	}
	// Both spellings of the semantic convention must be read: SDKs emit either
	// depending on their age, and honouring only one silently loses half the
	// fleet's locations.
	for _, key := range []string{"code.filepath", "code.file.path", "code.lineno", "code.line.number"} {
		if !strings.Contains(sql, key) {
			t.Errorf("attribute %s is not read:\n%s", key, sql)
		}
	}
}

// Prove's argument turns on timeouts and on what the call site's dependency
// costs, so both have to be measured rather than inferred from the error count.
func TestCodeProofQuery_MeasuresTimeoutsAndDependencyLatency(t *testing.T) {
	sql, _ := buildCodeProofQuery("helios", codeProofCases()[0])
	for _, want := range []string{"timeouts", "dependency_p99_ns", "executions", "failures"} {
		if !strings.Contains(sql, want) {
			t.Errorf("%s is not measured:\n%s", want, sql)
		}
	}
	if !strings.Contains(sql, "quantileIf") {
		t.Errorf("the dependency percentile is not restricted to outbound spans:\n%s", sql)
	}
}

// A line of zero means "the whole file": a stack frame that lost its line
// still has to prove something, and binding line = 0 would match nothing.
func TestCodeProofQuery_LineIsOptional(t *testing.T) {
	withLine, withLineArgs := buildCodeProofQuery("helios", codeProofCases()[0])
	withoutLine, withoutLineArgs := buildCodeProofQuery("helios", codeProofCases()[1])
	if len(withLineArgs) <= len(withoutLineArgs) {
		t.Fatalf("the line predicate is not conditional: %d vs %d args", len(withLineArgs), len(withoutLineArgs))
	}
	if strings.Contains(withoutLine, "line_number = ?") {
		t.Errorf("a proof without a line still filters by one:\n%s", withoutLine)
	}
	_ = withLine
}
