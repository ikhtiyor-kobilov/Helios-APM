package code

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// The generic source scanner.
//
// One line-at-a-time pass driven by the per-language table in lang.go. It
// tracks a block stack — symbols, loops, try/catch, transactions — and records
// every call with the context it was made in.
//
// A scanner rather than a parser per language, for one reason that matters:
// the analyses above this file need *block context*, not a syntax tree. "Is
// this query inside a loop", "is this HTTP call inside a transaction", "does
// this catch block swallow what it caught" are all answered by a stack of
// open blocks, and a stack of open blocks is what a brace counter and an
// indentation counter both give you. The cost is precision on pathological
// formatting; the benefit is that four languages share one implementation
// that every rule, the call graph and the endpoint map read the same way.

// Parser turns one file's source into facts.
type Parser interface {
	Parse(file string, src []byte) (FileFacts, error)
}

// ParserFor returns the parser for a language.
func ParserFor(lang Language) (Parser, bool) {
	if lang == LangGo {
		return goParser{}, true
	}
	if spec, ok := langSpecs[lang]; ok {
		return &scanner{spec: spec}, true
	}
	return nil, false
}

// Parse detects the language from the path and parses.
func Parse(file string, src []byte) (FileFacts, error) {
	lang := DetectLanguage(file)
	parser, ok := ParserFor(lang)
	if !ok {
		return FileFacts{}, fmt.Errorf("no parser for %q", file)
	}
	return parser.Parse(file, src)
}

type blockKind int

const (
	blockSymbol blockKind = iota
	blockLoop
	blockTry
	blockCatch
	blockOther
)

type block struct {
	kind  blockKind
	level int
	// symbol indexes into FileFacts.Symbols for blockSymbol, and is -1
	// otherwise.
	symbol int
	// handler indexes into FileFacts.Handlers for blockCatch.
	handler int
	// transaction is set on a symbol block once a transaction is opened inside
	// it. Scoping it to the symbol rather than to a brace pair is deliberate:
	// most frameworks open a transaction with a call or an annotation and
	// commit it at the end of the method, and there is no brace to follow.
	transaction bool
	// retry describes a retry configuration seen in this block.
	attempts int
	backoff  bool
	startAt  int
}

type scanner struct {
	spec *langSpec
}

func (s *scanner) Parse(file string, src []byte) (FileFacts, error) {
	lines := strings.Split(strings.ReplaceAll(string(src), "\r\n", "\n"), "\n")
	st := &scanState{
		spec:  s.spec,
		facts: FileFacts{File: file, Language: s.spec.lang, Lines: len(lines)},
	}
	for i, raw := range lines {
		st.line(i+1, raw)
	}
	st.closeAll(len(lines))
	st.finish()
	return st.facts, nil
}

type scanState struct {
	spec  *langSpec
	facts FileFacts

	blocks         []block
	depth          int
	inBlockComment bool

	class        string
	classRoute   string
	pendingRoute *Route
	pendingAsync bool
	lastCodeLine int
}

func (st *scanState) line(number int, raw string) {
	code := st.strip(raw)
	trimmed := strings.TrimSpace(code)

	// Annotations, imports and route registrations are matched against the
	// source with its string literals intact: the route path lives inside one.
	st.matchImports(number, raw)
	st.matchFeatures(raw)

	if trimmed == "" {
		return
	}

	if st.spec.braces {
		st.popBraces(number, code)
	} else {
		st.popIndent(number, raw)
	}

	st.matchRoutes(number, raw)

	opened := st.matchDeclaration(number, raw, code)
	if !opened {
		st.matchBlocks(number, raw, code)
		st.recordCalls(number, raw, code)
	}

	if st.spec.braces {
		st.depth += strings.Count(code, "{") - strings.Count(code, "}")
		if st.depth < 0 {
			st.depth = 0
		}
	}
	st.lastCodeLine = number
}

// strip removes comments and blanks out string literals so that braces and
// parentheses inside them cannot move the block stack.
func (st *scanState) strip(raw string) string {
	out := raw
	if st.spec.blockComment[0] != "" {
		for {
			if st.inBlockComment {
				end := strings.Index(out, st.spec.blockComment[1])
				if end < 0 {
					return ""
				}
				out = out[end+len(st.spec.blockComment[1]):]
				st.inBlockComment = false
				continue
			}
			start := strings.Index(out, st.spec.blockComment[0])
			if start < 0 {
				break
			}
			rest := out[start+len(st.spec.blockComment[0]):]
			end := strings.Index(rest, st.spec.blockComment[1])
			if end < 0 {
				st.inBlockComment = true
				out = out[:start]
				break
			}
			out = out[:start] + " " + rest[end+len(st.spec.blockComment[1]):]
		}
	}
	for _, marker := range st.spec.lineComment {
		if idx := strings.Index(out, marker); idx >= 0 {
			out = out[:idx]
		}
	}
	return blankStrings(out)
}

// blankStrings replaces the contents of string literals with spaces, keeping
// the line's length so column arithmetic still lines up.
func blankStrings(in string) string {
	var out strings.Builder
	out.Grow(len(in))
	var quote rune
	escaped := false
	for _, ch := range in {
		switch {
		case escaped:
			escaped = false
			out.WriteRune(' ')
		case quote != 0:
			if ch == '\\' {
				escaped = true
				out.WriteRune(' ')
				continue
			}
			if ch == quote {
				quote = 0
				out.WriteRune(ch)
				continue
			}
			out.WriteRune(' ')
		case ch == '\'' || ch == '"' || ch == '`':
			quote = ch
			out.WriteRune(ch)
		default:
			out.WriteRune(ch)
		}
	}
	return out.String()
}

func (st *scanState) popBraces(number int, code string) {
	closing := strings.Count(code, "}")
	if closing == 0 {
		return
	}
	depthAfter := st.depth - closing + strings.Count(code, "{")
	for len(st.blocks) > 0 && depthAfter < st.blocks[len(st.blocks)-1].level {
		st.pop(number)
	}
}

func (st *scanState) popIndent(number int, raw string) {
	indent := indentOf(raw)
	for len(st.blocks) > 0 && indent <= st.blocks[len(st.blocks)-1].level {
		st.pop(st.lastCodeLine)
	}
	_ = number
}

func indentOf(raw string) int {
	width := 0
	for _, ch := range raw {
		switch ch {
		case ' ':
			width++
		case '\t':
			width += 4
		default:
			return width
		}
	}
	return width
}

func (st *scanState) pop(endLine int) {
	top := st.blocks[len(st.blocks)-1]
	st.blocks = st.blocks[:len(st.blocks)-1]
	switch top.kind {
	case blockSymbol:
		if top.symbol >= 0 && top.symbol < len(st.facts.Symbols) {
			st.facts.Symbols[top.symbol].EndLine = endLine
		}
	case blockCatch:
		if top.handler >= 0 && top.handler < len(st.facts.Handlers) {
			st.facts.Handlers[top.handler].Body = maxInt(0, endLine-top.startAt)
		}
	}
}

func (st *scanState) closeAll(endLine int) {
	for len(st.blocks) > 0 {
		st.pop(endLine)
	}
}

func (st *scanState) push(kind blockKind, number int, raw, code string, symbol, handler int) {
	level := st.depth + strings.Count(code, "{") - strings.Count(code, "}")
	if !st.spec.braces {
		level = indentOf(raw)
	}
	st.blocks = append(st.blocks, block{kind: kind, level: level, symbol: symbol, handler: handler, startAt: number})
}

// matchDeclaration recognises a class or function declaration and opens a
// block for it. It reports whether the line was a declaration, because a
// declaration line's own parentheses are a parameter list, not calls.
func (st *scanState) matchDeclaration(number int, raw, code string) bool {
	for _, pattern := range st.spec.classes {
		if match := pattern.FindStringSubmatch(code); match != nil {
			name := namedGroup(pattern, match, "name")
			kind := SymbolClass
			if strings.Contains(code, "interface ") {
				kind = SymbolInterface
			}
			st.class = name
			st.facts.Symbols = append(st.facts.Symbols, Symbol{
				File: st.facts.File, Name: name, Kind: kind,
				StartLine: number, Signature: strings.TrimSpace(raw), Exported: exportedName(name, code),
			})
			st.push(blockSymbol, number, raw, code, len(st.facts.Symbols)-1, -1)
			return true
		}
	}
	for _, pattern := range st.spec.functions {
		match := pattern.FindStringSubmatch(code)
		if match == nil {
			continue
		}
		name := namedGroup(pattern, match, "name")
		if name == "" {
			continue
		}
		if _, skip := skipCallees[name]; skip {
			continue
		}
		kind := SymbolFunction
		receiver := ""
		if st.insideClass() {
			kind = SymbolMethod
			receiver = st.class
			if name == "constructor" || name == "__init__" || name == st.class {
				kind = SymbolConstructor
			}
		}
		symbol := Symbol{
			File: st.facts.File, Name: name, Kind: kind, Receiver: receiver,
			StartLine: number, Signature: strings.TrimSpace(raw),
			Exported: exportedName(name, code),
			Async:    st.asyncLine(code),
		}
		st.facts.Symbols = append(st.facts.Symbols, symbol)
		index := len(st.facts.Symbols) - 1
		st.push(blockSymbol, number, raw, code, index, -1)
		if st.pendingRoute != nil {
			route := *st.pendingRoute
			route.Handler = symbol.Qualified()
			route.Controller = receiver
			route.Path = joinRoute(st.classRoute, route.Path)
			st.facts.Routes = append(st.facts.Routes, route)
			st.pendingRoute = nil
		}
		return true
	}
	return false
}

func (st *scanState) insideClass() bool {
	for _, blk := range st.blocks {
		if blk.kind != blockSymbol || blk.symbol < 0 {
			continue
		}
		switch st.facts.Symbols[blk.symbol].Kind {
		case SymbolClass, SymbolInterface:
			return true
		}
	}
	return false
}

func (st *scanState) asyncLine(code string) bool {
	for _, marker := range st.spec.async {
		if strings.Contains(code, marker) {
			return true
		}
	}
	return false
}

// matchBlocks opens loop, try and catch blocks and records transactions and
// retry configuration on the enclosing symbol.
func (st *scanState) matchBlocks(number int, raw, code string) {
	for _, pattern := range st.spec.loops {
		if pattern.MatchString(code) {
			st.push(blockLoop, number, raw, code, -1, -1)
			break
		}
	}
	if st.spec.tryBlock != nil && st.spec.tryBlock.MatchString(code) {
		st.push(blockTry, number, raw, code, -1, -1)
	}
	if st.spec.catch != nil {
		if match := st.spec.catch.FindStringSubmatch(code); match != nil {
			caught := strings.TrimSpace(namedGroup(st.spec.catch, match, "caught"))
			handler := Handler{
				File: st.facts.File, Line: number, Symbol: st.currentSymbol(),
				Caught: caught, Broad: broadCatch(caught), Text: strings.TrimSpace(raw),
			}
			st.facts.Handlers = append(st.facts.Handlers, handler)
			st.push(blockCatch, number, raw, code, -1, len(st.facts.Handlers)-1)
		}
	}
	if ClassifyCall("", code) == CallTransaction || strings.Contains(code, "@Transactional") {
		st.markTransaction()
	}
	if match := attemptsPattern.FindStringSubmatch(code); match != nil {
		attempts, _ := strconv.Atoi(match[1])
		st.markRetry(attempts, HasBackoffHint(code))
	} else if strings.Contains(strings.ToLower(code), "retry") {
		st.markRetry(0, HasBackoffHint(code))
	}
}

func (st *scanState) markTransaction() {
	for i := len(st.blocks) - 1; i >= 0; i-- {
		if st.blocks[i].kind == blockSymbol {
			st.blocks[i].transaction = true
			return
		}
	}
}

func (st *scanState) markRetry(attempts int, backoff bool) {
	for i := len(st.blocks) - 1; i >= 0; i-- {
		if st.blocks[i].kind != blockSymbol {
			continue
		}
		if attempts > st.blocks[i].attempts {
			st.blocks[i].attempts = attempts
		}
		st.blocks[i].backoff = st.blocks[i].backoff || backoff
		return
	}
}

func (st *scanState) currentSymbol() string {
	for i := len(st.blocks) - 1; i >= 0; i-- {
		blk := st.blocks[i]
		if blk.kind != blockSymbol || blk.symbol < 0 {
			continue
		}
		symbol := st.facts.Symbols[blk.symbol]
		if symbol.Kind == SymbolClass || symbol.Kind == SymbolInterface {
			continue
		}
		return symbol.Qualified()
	}
	return ""
}

// context collapses the open block stack into the fields a CallSite carries.
func (st *scanState) context() (loops int, tx, catch, async bool, attempts int, backoff bool) {
	for _, blk := range st.blocks {
		switch blk.kind {
		case blockLoop:
			loops++
		case blockCatch:
			catch = true
		case blockSymbol:
			if blk.transaction {
				tx = true
			}
			if blk.attempts > attempts {
				attempts = blk.attempts
			}
			backoff = backoff || blk.backoff
			if blk.symbol >= 0 && st.facts.Symbols[blk.symbol].Async {
				async = true
			}
		}
	}
	return loops, tx, catch, async, attempts, backoff
}

func (st *scanState) recordCalls(number int, raw, code string) {
	loops, tx, catch, async, attempts, backoff := st.context()
	symbol := st.currentSymbol()
	timeout := HasTimeoutHint(raw)
	timeoutMS, _ := TimeoutHintMS(raw)
	seen := map[string]struct{}{}
	for _, match := range callPattern.FindAllStringSubmatch(code, -1) {
		callee := match[1]
		base := callee
		if idx := strings.LastIndex(callee, "."); idx >= 0 {
			base = callee[idx+1:]
		}
		if _, skip := skipCallees[base]; skip {
			continue
		}
		if _, skip := skipCallees[callee]; skip {
			continue
		}
		if _, dup := seen[callee]; dup {
			continue
		}
		seen[callee] = struct{}{}
		st.facts.Calls = append(st.facts.Calls, CallSite{
			File: st.facts.File, Line: number, Symbol: symbol, Callee: callee,
			Kind: ClassifyCall(callee, raw), Text: strings.TrimSpace(raw),
			LoopDepth: loops, InTransaction: tx, InCatch: catch,
			InAsync:    async || strings.Contains(code, "await "),
			HasTimeout: timeout, TimeoutMS: timeoutMS,
			HasBackoff: backoff, Attempts: attempts,
		})
	}
	if catch {
		st.noteHandlerBody(raw, code)
	}
}

// noteHandlerBody records whether the innermost catch block logs or rethrows.
// A broad catch that does neither is RULE-012's swallowed exception.
func (st *scanState) noteHandlerBody(raw, code string) {
	for i := len(st.blocks) - 1; i >= 0; i-- {
		if st.blocks[i].kind != blockCatch {
			continue
		}
		index := st.blocks[i].handler
		if index < 0 || index >= len(st.facts.Handlers) {
			return
		}
		lowered := strings.ToLower(code)
		if strings.Contains(lowered, "throw") || strings.Contains(lowered, "raise") ||
			strings.Contains(lowered, "return err") || strings.Contains(lowered, "panic(") {
			st.facts.Handlers[index].Rethrows = true
		}
		for _, marker := range []string{"log", "logger", "slog", "console.error", "printstacktrace", "capture"} {
			if strings.Contains(lowered, marker) {
				st.facts.Handlers[index].Logs = true
				break
			}
		}
		_ = raw
		return
	}
}

func (st *scanState) matchImports(number int, raw string) {
	for _, pattern := range st.spec.imports {
		if match := pattern.FindStringSubmatch(raw); match != nil {
			path := namedGroup(pattern, match, "path")
			if path == "" {
				continue
			}
			st.facts.Imports = append(st.facts.Imports, Import{File: st.facts.File, Path: path, Line: number})
			return
		}
	}
}

// matchFeatures records the file-level capabilities the rule engine checks
// before it reports one missing.
func (st *scanState) matchFeatures(raw string) {
	lowered := strings.ToLower(raw)
	for _, marker := range []string{"circuitbreaker", "circuit_breaker", "hystrix", "resilience4j", "breaker.", "opossum"} {
		if strings.Contains(lowered, marker) {
			st.facts.Features.CircuitBreaker = true
			break
		}
	}
	for _, marker := range []string{"cache", "redis", "memcache"} {
		if strings.Contains(lowered, marker) {
			st.facts.Features.Cache = true
			break
		}
	}
	for _, marker := range []string{"async ", "await ", "goroutine", "coroutine"} {
		if strings.Contains(lowered, marker) {
			st.facts.Features.Async = true
			break
		}
	}
}

func (st *scanState) matchRoutes(number int, raw string) {
	for _, pattern := range st.spec.routes {
		if match := pattern.FindStringSubmatch(raw); match != nil {
			method := strings.ToUpper(namedGroup(pattern, match, "method"))
			if method == "ALL" {
				method = "*"
			}
			st.facts.Routes = append(st.facts.Routes, Route{
				File: st.facts.File, Line: number, Method: method,
				Path:    joinRoute(st.classRoute, namedGroup(pattern, match, "path")),
				Handler: st.currentSymbol(), Controller: st.class,
			})
			return
		}
	}
	for _, pattern := range st.spec.annotations {
		match := pattern.FindStringSubmatch(raw)
		if match == nil {
			continue
		}
		path := namedGroup(pattern, match, "path")
		method := strings.ToUpper(namedGroup(pattern, match, "method"))
		if method == "" || method == "ROUTE" {
			// `@Controller('orders')` and `@RequestMapping("/api")` declare a
			// prefix rather than a route; the methods below inherit it. A
			// Flask `@app.route` with no methods= is a GET.
			if strings.Contains(raw, "Controller") || strings.Contains(raw, "RequestMapping") {
				st.classRoute = path
				return
			}
			method = "GET"
			if idx := strings.Index(strings.ToUpper(raw), "METHODS"); idx >= 0 {
				if found := methodInList(raw[idx:]); found != "" {
					method = found
				}
			}
		}
		// The route belongs to the next declaration, which has not been seen
		// yet: decorators and annotations precede what they decorate.
		st.pendingRoute = &Route{File: st.facts.File, Line: number, Method: method, Path: path}
		return
	}
}

var methodPattern = regexp.MustCompile(`(?i)\b(GET|POST|PUT|PATCH|DELETE|HEAD|OPTIONS)\b`)

func methodInList(in string) string {
	if match := methodPattern.FindString(in); match != "" {
		return strings.ToUpper(match)
	}
	return ""
}

// finish runs the passes that need the whole file: marking calls a cache in
// the same symbol already fronts, and dropping symbols the scanner opened but
// never closed sanely.
func (st *scanState) finish() {
	cached := map[string]bool{}
	for _, call := range st.facts.Calls {
		if call.Kind == CallCache {
			cached[call.Symbol] = true
		}
	}
	for i, call := range st.facts.Calls {
		if call.Kind != CallCache && cached[call.Symbol] {
			st.facts.Calls[i].Cached = true
		}
	}
	for i, symbol := range st.facts.Symbols {
		if symbol.EndLine < symbol.StartLine {
			st.facts.Symbols[i].EndLine = symbol.StartLine
		}
	}
}

func broadCatch(caught string) bool {
	normalized := strings.ToLower(strings.TrimSpace(caught))
	normalized = strings.TrimSuffix(strings.TrimPrefix(normalized, "("), ")")
	if normalized == "" || normalized == "*" {
		return true
	}
	for _, broad := range []string{"exception", "throwable", "error", "runtimeexception", "baseexception", "any", "unknown"} {
		if normalized == broad || strings.HasSuffix(normalized, "."+broad) {
			return true
		}
	}
	return false
}

func exportedName(name, code string) bool {
	if name == "" {
		return false
	}
	if strings.Contains(code, "export ") || strings.Contains(code, "public ") {
		return true
	}
	first := name[0]
	return first >= 'A' && first <= 'Z'
}

func joinRoute(prefix, path string) string {
	prefix = strings.TrimSpace(prefix)
	path = strings.TrimSpace(path)
	switch {
	case prefix == "":
		return normalizeRoute(path)
	case path == "":
		return normalizeRoute(prefix)
	default:
		return normalizeRoute(strings.TrimRight(prefix, "/") + "/" + strings.TrimLeft(path, "/"))
	}
}

func normalizeRoute(path string) string {
	if path == "" {
		return ""
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	if len(path) > 1 {
		path = strings.TrimRight(path, "/")
	}
	return path
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
