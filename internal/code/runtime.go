package code

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Runtime → source mapping.
//
// This is the flagship of the phase: a span, a log line or an error
// fingerprint becomes a file, a line, a symbol and a commit. There are four
// ways to get there and they are not equally trustworthy, so every answer
// carries the method that produced it and a confidence, and a caller gets a
// ranked list rather than a single answer dressed up as a fact.
//
//	code attributes   the instrumentation said so                      1.00
//	stack frame       a frame matched an indexed symbol                0.85
//	endpoint          the route's handler, function-level, no line     0.65
//	call path         a descent from the handler through the graph     0.45
//
// The floor matters as much as the ceiling. A 0.45 answer is shown as a
// suggestion, and nothing downstream is allowed to call it the root cause.

// MappingMethod is how a location was arrived at.
type MappingMethod string

const (
	MethodCodeAttributes MappingMethod = "code_attributes"
	MethodStackFrame     MappingMethod = "stack_frame"
	MethodEndpoint       MappingMethod = "endpoint"
	MethodCallPath       MappingMethod = "call_path"
	MethodFingerprint    MappingMethod = "fingerprint"
)

var methodConfidence = map[MappingMethod]float64{
	MethodCodeAttributes: 1.00,
	MethodStackFrame:     0.85,
	MethodFingerprint:    0.80,
	MethodEndpoint:       0.65,
	MethodCallPath:       0.45,
}

// Location is one resolved source location.
type Location struct {
	File     string `json:"file"`
	Line     int    `json:"line,omitempty"`
	Function string `json:"function,omitempty"`
	Symbol   string `json:"symbol,omitempty"`
	Package  string `json:"package,omitempty"`

	Method     MappingMethod `json:"mapping_method"`
	Confidence float64       `json:"confidence"`
	// Explanation says, in one sentence, why this location was produced. An
	// operator who disagrees with a mapping needs to see the step that made
	// it, not just its score.
	Explanation string `json:"explanation"`

	Commit string `json:"commit,omitempty"`
	Links  Links  `json:"links,omitzero"`
}

// Signal is what the mapper is given: whatever the runtime happened to carry.
//
// Every field is optional, and the mapper uses the strongest combination
// present. That is deliberate — instrumentation quality varies per service,
// and a mapper that requires code attributes would work on exactly the
// services that need it least.
type Signal struct {
	Service string
	// CodeFile, CodeLine and CodeFunction are OpenTelemetry's `code.filepath`,
	// `code.lineno` and `code.function` attributes.
	CodeFile     string
	CodeLine     int
	CodeFunction string
	// Stack is a raw stack trace or exception body.
	Stack string
	// HTTPMethod and HTTPRoute come from the span.
	HTTPMethod string
	HTTPRoute  string
	// Operation is the span name, used only as a last resort: some
	// instrumentations name spans after the handler function.
	Operation string
	// FingerprintFile and FingerprintLine come from an error fingerprint that
	// already carried a location.
	FingerprintFile string
	FingerprintLine int
	Commit          string
}

// Locate resolves a runtime signal to ranked source locations.
func Locate(lookup *Lookup, repo Repository, signal Signal) []Location {
	if lookup == nil {
		return nil
	}
	var found []Location
	add := func(loc Location) {
		if loc.File == "" && loc.Symbol == "" {
			return
		}
		loc.Confidence = methodConfidence[loc.Method]
		found = append(found, loc)
	}

	if file := normalizeSourcePath(signal.CodeFile, lookup); file != "" {
		location := Location{
			File: file, Line: signal.CodeLine, Function: signal.CodeFunction,
			Method:      MethodCodeAttributes,
			Explanation: "the span carried code.filepath and code.lineno",
		}
		if symbol, ok := lookup.SymbolAt(file, signal.CodeLine); ok {
			location.Symbol = symbol.Qualified()
			location.Package = symbol.Package
			if location.Function == "" {
				location.Function = symbol.Name
			}
		}
		add(location)
	}

	for _, frame := range ParseStack(signal.Stack) {
		file := normalizeSourcePath(frame.File, lookup)
		if file == "" && frame.Function != "" {
			for _, symbol := range lookup.SymbolsNamed(frame.Function) {
				add(Location{
					File: symbol.File, Line: symbol.StartLine, Function: symbol.Name,
					Symbol: symbol.Qualified(), Package: symbol.Package,
					Method:      MethodStackFrame,
					Explanation: "a stack frame named " + frame.Function + ", which this repository defines",
				})
				break
			}
			continue
		}
		if file == "" {
			continue
		}
		location := Location{
			File: file, Line: frame.Line, Function: frame.Function,
			Method:      MethodStackFrame,
			Explanation: "the top stack frame this repository owns",
		}
		if symbol, ok := lookup.SymbolAt(file, frame.Line); ok {
			location.Symbol = symbol.Qualified()
			location.Package = symbol.Package
		}
		add(location)
		break
	}

	if signal.FingerprintFile != "" {
		if file := normalizeSourcePath(signal.FingerprintFile, lookup); file != "" {
			location := Location{
				File: file, Line: signal.FingerprintLine, Method: MethodFingerprint,
				Explanation: "the error fingerprint recorded this location",
			}
			if symbol, ok := lookup.SymbolAt(file, signal.FingerprintLine); ok {
				location.Symbol = symbol.Qualified()
				location.Function = symbol.Name
			}
			add(location)
		}
	}

	if route, ok := lookup.Route(signal.HTTPMethod, signal.HTTPRoute); ok && signal.HTTPRoute != "" {
		add(Location{
			File: route.File, Line: route.Line, Function: route.Handler, Symbol: route.Handler,
			Method:      MethodEndpoint,
			Explanation: "the route " + strings.TrimSpace(route.Method+" "+route.Path) + " is registered here",
		})
		for _, symbol := range lookup.CallPath(route.Handler, 4) {
			add(Location{
				File: symbol.File, Line: symbol.StartLine, Function: symbol.Name,
				Symbol: symbol.Qualified(), Package: symbol.Package,
				Method:      MethodCallPath,
				Explanation: "reached from " + route.Handler + " through the call graph",
			})
		}
	}

	if len(found) == 0 && signal.Operation != "" {
		for _, symbol := range lookup.SymbolsNamed(signal.Operation) {
			add(Location{
				File: symbol.File, Line: symbol.StartLine, Function: symbol.Name,
				Symbol: symbol.Qualified(), Method: MethodCallPath,
				Explanation: "the span name matches a symbol in this repository",
			})
			break
		}
	}

	commit := signal.Commit
	for i := range found {
		if found[i].Commit == "" {
			found[i].Commit = commit
		}
		found[i].Links = repo.LinksFor(found[i].Commit, found[i].File, found[i].Line, found[i].Commit)
	}
	return dedupeLocations(found)
}

func dedupeLocations(in []Location) []Location {
	sort.SliceStable(in, func(i, j int) bool { return in[i].Confidence > in[j].Confidence })
	seen := map[string]struct{}{}
	out := make([]Location, 0, len(in))
	for _, location := range in {
		key := locationKey(location.File, location.Line) + "|" + location.Symbol
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, location)
	}
	return out
}

// Frame is one parsed stack frame.
type Frame struct {
	Function string
	File     string
	Line     int
}

var framePatterns = []*regexp.Regexp{
	// Java / .NET:  at com.acme.pay.Client.charge(Client.java:184)
	regexp.MustCompile(`at\s+(?P<fn>[\w$.<>]+)\((?P<file>[\w./\\-]+):(?P<line>\d+)\)`),
	// Python:  File "/app/pay/client.py", line 184, in charge
	regexp.MustCompile(`File "(?P<file>[^"]+)", line (?P<line>\d+), in (?P<fn>[\w.<>]+)`),
	// Node:  at charge (/app/src/pay.js:184:12)
	regexp.MustCompile(`at\s+(?P<fn>[\w$.<>]+)\s+\((?P<file>[^:)]+):(?P<line>\d+):\d+\)`),
	// Go:  /app/internal/pay/client.go:184 +0x1f
	regexp.MustCompile(`(?P<file>[\w./-]+\.go):(?P<line>\d+)`),
	// A bare "file:line" that survived whatever produced the trace.
	regexp.MustCompile(`(?P<file>[\w./-]+\.(?:ts|js|py|java|rb|kt|cs)):(?P<line>\d+)`),
}

// ParseStack extracts frames from a stack trace, outermost first.
//
// One regular expression per runtime, tried in order. This is not a parser for
// any of those languages' traces — it is a recogniser for the file-and-line
// shape each of them prints, which is all the mapping needs.
func ParseStack(stack string) []Frame {
	if strings.TrimSpace(stack) == "" {
		return nil
	}
	frames := []Frame{}
	for _, line := range strings.Split(stack, "\n") {
		for _, pattern := range framePatterns {
			match := pattern.FindStringSubmatch(line)
			if match == nil {
				continue
			}
			number, err := strconv.Atoi(namedGroup(pattern, match, "line"))
			if err != nil {
				continue
			}
			frames = append(frames, Frame{
				Function: namedGroup(pattern, match, "fn"),
				File:     namedGroup(pattern, match, "file"),
				Line:     number,
			})
			break
		}
	}
	return frames
}

// normalizeSourcePath turns a runtime path into a repository-relative one.
//
// Runtime paths are absolute and reflect the build container's layout:
// `/app/internal/pay/client.go`, `/usr/src/app/src/pay.ts`,
// `C:\build\Pay.java`. The index holds repository-relative paths. Matching by
// longest suffix is what bridges the two without asking anybody to configure a
// prefix, and an unmatched path returns empty rather than a guess.
func normalizeSourcePath(path string, lookup *Lookup) string {
	path = strings.TrimSpace(strings.ReplaceAll(path, "\\", "/"))
	if path == "" || lookup == nil {
		return ""
	}
	if _, ok := lookup.byFile[path]; ok {
		return path
	}
	best, bestScore := "", 0
	for candidate := range lookup.byFile {
		score := suffixSegments(candidate, path)
		if score > bestScore {
			best, bestScore = candidate, score
		}
	}
	// One shared segment is a filename collision — every repository has more
	// than one `client.go` — so a match has to agree on at least the file and
	// its directory, unless the file name is unique in the index.
	if bestScore >= 2 {
		return best
	}
	if bestScore == 1 && uniqueBase(lookup, path) {
		return best
	}
	return ""
}

func suffixSegments(candidate, path string) int {
	left := strings.Split(strings.Trim(candidate, "/"), "/")
	right := strings.Split(strings.Trim(path, "/"), "/")
	matched := 0
	for i := 1; i <= len(left) && i <= len(right); i++ {
		if left[len(left)-i] != right[len(right)-i] {
			break
		}
		matched++
	}
	return matched
}

func uniqueBase(lookup *Lookup, path string) bool {
	base := path[strings.LastIndex(path, "/")+1:]
	count := 0
	for candidate := range lookup.byFile {
		if strings.HasSuffix(candidate, "/"+base) || candidate == base {
			count++
		}
	}
	return count == 1
}

var routeParam = regexp.MustCompile(`\{[^/}]*\}|:[^/]+|<[^/>]+>|\*+`)

// RouteShape is the exported form, for a store that has to persist the
// normalised route alongside the written one.
func RouteShape(path string) string { return routeShape(path) }

// routeShape normalises a route so the same endpoint written by two
// frameworks compares equal: `/orders/{id}`, `/orders/:id` and `/orders/<id>`
// all become `/orders/*`.
func routeShape(path string) string {
	path = strings.TrimSpace(strings.ToLower(path))
	if path == "" {
		return ""
	}
	path = routeParam.ReplaceAllString(path, "*")
	path = normalizeRoute(path)
	return path
}
