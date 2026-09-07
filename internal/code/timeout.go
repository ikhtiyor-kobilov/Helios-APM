package code

import (
	"regexp"
	"strconv"
	"strings"
)

// The configured timeout budget, read out of the source.
//
// The rest of the package records that a timeout exists (CallSite.HasTimeout).
// This file reads how long it is, which is a different and stricter job: the
// number ends up in an argument that accuses a dependency of blowing its
// caller's budget, so a figure that was guessed rather than read would put a
// fabrication at the centre of a diagnosis.
//
// The rule that follows from that: a number is only read when the source
// states its unit. `timeout=3` is three seconds in one library, three
// milliseconds in another and three retries in a third, and a diagnosis built
// on the wrong reading of it is off by a thousand.

var (
	// goDurationProduct is `2*time.Second` and `2 * time.Second`.
	goDurationProduct = regexp.MustCompile(`(?i)(\d+(?:\.\d+)?)\s*\*\s*time\.(Nanosecond|Microsecond|Millisecond|Second|Minute|Hour)`)
	// goDurationReversed is the same written the other way round.
	goDurationReversed = regexp.MustCompile(`(?i)time\.(Nanosecond|Microsecond|Millisecond|Second|Minute|Hour)\s*\*\s*(\d+(?:\.\d+)?)`)
	// goDurationBare is `time.Second` with no multiplier, which is one of it.
	goDurationBare = regexp.MustCompile(`(?i)time\.(Nanosecond|Microsecond|Millisecond|Second|Minute|Hour)\b`)
	// durationLiteral is `30s`, `250ms`, `'1500ms'` — the form Java, Node,
	// YAML and every configuration file in between write.
	durationLiteral = regexp.MustCompile(`(?i)(?:^|[^\w.])(\d+(?:\.\d+)?)\s*(ns|us|µs|ms|s|m|h)(?:$|[^\w])`)
	// keyedUnit is a key that carries the unit in its own name:
	// `timeout_ms = 3000`, `socketTimeoutSeconds: 4`.
	keyedUnit = regexp.MustCompile(`(?i)timeout[_\- ]?(milliseconds|millis|ms|seconds|secs|sec)\s*[:=]\s*(\d+(?:\.\d+)?)`)
)

// unitMS is how many milliseconds one of each unit is.
var unitMS = map[string]float64{
	"nanosecond": 1e-6, "ns": 1e-6,
	"microsecond": 1e-3, "us": 1e-3, "µs": 1e-3,
	"millisecond": 1, "ms": 1, "millis": 1, "milliseconds": 1,
	"second": 1000, "s": 1000, "sec": 1000, "secs": 1000, "seconds": 1000,
	"minute": 60000, "m": 60000,
	"hour": 3.6e6, "h": 3.6e6,
}

// TimeoutHintMS reads the timeout budget a source line states, in
// milliseconds.
//
// The line must name a timeout — HasTimeoutHint's own gate — before any number
// on it is read at all. Without that gate `500m` in a resource limit and `30s`
// in a cron expression would both be reported as timeouts.
//
// When a line states several budgets, the largest is returned. The number is
// used to argue that a dependency exceeded the caller's budget, and the
// conservative claim is the one that holds against the most generous budget
// configured at that location.
func TimeoutHintMS(line string) (float64, bool) {
	if !HasTimeoutHint(line) {
		return 0, false
	}
	best, found := 0.0, false
	record := func(ms float64) {
		if ms <= 0 {
			return
		}
		if !found || ms > best {
			best, found = ms, true
		}
	}
	for _, match := range goDurationProduct.FindAllStringSubmatch(line, -1) {
		record(scaled(match[1], match[2]))
	}
	for _, match := range goDurationReversed.FindAllStringSubmatch(line, -1) {
		record(scaled(match[2], match[1]))
	}
	for _, match := range goDurationBare.FindAllStringSubmatch(line, -1) {
		record(scaled("1", match[1]))
	}
	for _, match := range durationLiteral.FindAllStringSubmatch(line, -1) {
		record(scaled(match[1], match[2]))
	}
	for _, match := range keyedUnit.FindAllStringSubmatch(line, -1) {
		record(scaled(match[2], match[1]))
	}
	return best, found
}

// scaled converts a written number and its unit into milliseconds.
func scaled(number, unit string) float64 {
	value, err := strconv.ParseFloat(number, 64)
	if err != nil {
		return 0
	}
	factor, ok := unitMS[strings.ToLower(unit)]
	if !ok {
		return 0
	}
	return value * factor
}

// callTimeoutMS is the budget in force at one call: what the call line itself
// states, and otherwise what the enclosing function put on its context.
//
// The line wins because it is the narrower statement. A function with a
// thirty-second deadline that passes a one-second timeout to one client has
// bounded that client at one second, and reporting thirty would excuse a
// dependency that in fact blew its budget.
func callTimeoutMS(text string, scopeMS float64) float64 {
	if ms, ok := TimeoutHintMS(text); ok {
		return ms
	}
	return scopeMS
}

// TimeoutBudget is one call whose timeout the source states, with the location
// a developer can check it at.
type TimeoutBudget struct {
	File   string   `json:"file"`
	Line   int      `json:"line"`
	Symbol string   `json:"symbol,omitempty"`
	Callee string   `json:"callee,omitempty"`
	Kind   CallKind `json:"kind"`
	// TimeoutMS is the budget in milliseconds. Always positive: a budget of
	// zero is an unknown, and unknowns are not stored.
	TimeoutMS float64 `json:"timeout_ms"`
}

// Budgets returns the stated timeout budgets of a file's outbound calls.
//
// Outbound only. A budget on a lock acquisition or a sleep is real code, but
// the question this feeds — did the dependency exceed what its caller was
// willing to wait — is about calls that leave the process.
func (f FileFacts) Budgets() []TimeoutBudget {
	budgets := make([]TimeoutBudget, 0, 4)
	for _, call := range f.Calls {
		if call.TimeoutMS <= 0 || !call.Kind.External() {
			continue
		}
		budgets = append(budgets, TimeoutBudget{
			File: call.File, Line: call.Line, Symbol: call.Symbol,
			Callee: call.Callee, Kind: call.Kind, TimeoutMS: call.TimeoutMS,
		})
	}
	return budgets
}

// BudgetAt is the timeout budget in force at a location.
//
// The line is matched through the enclosing symbol rather than exactly: a
// runtime frame points at the line that was executing, and the timeout was
// written wherever the call was made in the same function. Of several budgets
// in one function, the largest is returned, for the reason TimeoutHintMS gives.
func (l *Lookup) BudgetAt(file string, line int) (float64, bool) {
	symbol, hasSymbol := l.SymbolAt(file, line)
	best, found := 0.0, false
	for _, budget := range l.budgets {
		if budget.File != file {
			continue
		}
		sameSymbol := hasSymbol && budget.Symbol == symbol.Qualified()
		if !sameSymbol && budget.Line != line {
			continue
		}
		if !found || budget.TimeoutMS > best {
			best, found = budget.TimeoutMS, true
		}
	}
	return best, found
}

// MaxBudgetMS is the most generous budget the repository configures for a kind
// of call.
//
// The maximum, not the mean or the minimum, because of what the number is used
// for: "the dependency's p99 exceeded the caller's budget" is a claim that has
// to survive the most generous budget in the code to be worth making. The
// minimum would accuse a dependency on the strength of the one tight timeout
// somebody set on a health check.
func (l *Lookup) MaxBudgetMS(kind CallKind) (float64, bool) {
	best, found := 0.0, false
	for _, budget := range l.budgets {
		if kind != "" && budget.Kind != kind {
			continue
		}
		if !found || budget.TimeoutMS > best {
			best, found = budget.TimeoutMS, true
		}
	}
	return best, found
}

// callKindOf maps a runtime connection type onto the call kinds the parsers
// record. The vocabularies differ because they were measured differently: the
// runtime names the edge it observed, the parser names the API it read.
func callKindOf(connectionType string) CallKind {
	switch strings.ToLower(connectionType) {
	case "db", "database", "sql":
		return CallDatabase
	case "cache", "redis", "memcached":
		return CallCache
	case "messaging", "queue", "kafka", "rabbitmq":
		return CallQueue
	case "http", "https", "grpc", "rpc":
		return CallHTTP
	default:
		// Unknown asks for any outbound budget rather than none: an answer
		// from the wrong kind of call is still a configured budget, and the
		// alternative is leaving the rule unevaluable.
		return ""
	}
}
