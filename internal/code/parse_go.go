package code

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
)

// The Go parser.
//
// Go is the one language here that gets a real syntax tree rather than the
// line scanner, for three reasons: the platform itself is written in Go and
// its own repository is the first one anybody indexes, `go/ast` costs nothing
// to depend on, and the precision it buys — exact symbol bounds, exact call
// receivers, function-scoped analysis of whether a deadline exists — is
// exactly what the runtime→code mapping needs to be trustworthy.
//
// It emits the same FileFacts as the scanner, so nothing downstream knows or
// cares which parser produced a fact.

type goParser struct{}

func (goParser) Parse(file string, src []byte) (FileFacts, error) {
	fset := token.NewFileSet()
	parsed, err := parser.ParseFile(fset, file, src, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return FileFacts{}, fmt.Errorf("parse %s: %w", file, err)
	}
	lines := strings.Split(strings.ReplaceAll(string(src), "\r\n", "\n"), "\n")
	walker := &goWalk{
		fset:  fset,
		lines: lines,
		facts: FileFacts{File: file, Language: LangGo, Package: parsed.Name.Name, Lines: len(lines)},
	}
	walker.file(parsed)
	walker.finish()
	return walker.facts, nil
}

type goWalk struct {
	fset  *token.FileSet
	lines []string
	facts FileFacts

	symbol string
	// deadline is set while walking a function whose body derives a context
	// with a timeout or deadline. Every outbound call in that function then
	// counts as having a timeout, which is how Go actually expresses one:
	// the deadline is on the context, not on the call.
	deadline bool
	// deadlineMS is how long that deadline is, when the source stated it. The
	// bool above answers "is this call bounded"; this answers "by how much",
	// which is the number a diagnosis can put against a dependency's p99.
	deadlineMS float64
	attempts   int
	backoff    bool
}

type goCtx struct {
	loops int
	tx    bool
	catch bool
	async bool
}

func (w *goWalk) line(pos token.Pos) int { return w.fset.Position(pos).Line }

func (w *goWalk) text(pos token.Pos) string {
	line := w.line(pos)
	if line-1 < 0 || line-1 >= len(w.lines) {
		return ""
	}
	return strings.TrimSpace(w.lines[line-1])
}

func (w *goWalk) file(f *ast.File) {
	for _, decl := range f.Decls {
		switch node := decl.(type) {
		case *ast.GenDecl:
			w.genDecl(node)
		case *ast.FuncDecl:
			w.funcDecl(node)
		}
	}
	for _, imported := range f.Imports {
		path, err := strconv.Unquote(imported.Path.Value)
		if err != nil {
			continue
		}
		w.facts.Imports = append(w.facts.Imports, Import{File: w.facts.File, Path: path, Line: w.line(imported.Pos())})
		w.noteFeature(path)
	}
}

func (w *goWalk) genDecl(decl *ast.GenDecl) {
	for _, spec := range decl.Specs {
		typeSpec, ok := spec.(*ast.TypeSpec)
		if !ok {
			continue
		}
		kind := SymbolClass
		if _, isInterface := typeSpec.Type.(*ast.InterfaceType); isInterface {
			kind = SymbolInterface
		}
		w.facts.Symbols = append(w.facts.Symbols, Symbol{
			File: w.facts.File, Package: w.facts.Package, Name: typeSpec.Name.Name, Kind: kind,
			StartLine: w.line(typeSpec.Pos()), EndLine: w.line(typeSpec.End()),
			Signature: w.text(typeSpec.Pos()), Exported: typeSpec.Name.IsExported(),
		})
	}
}

func (w *goWalk) funcDecl(decl *ast.FuncDecl) {
	receiver := ""
	kind := SymbolFunction
	if decl.Recv != nil && len(decl.Recv.List) > 0 {
		receiver = strings.TrimPrefix(exprString(decl.Recv.List[0].Type), "*")
		kind = SymbolMethod
	}
	name := decl.Name.Name
	if strings.HasPrefix(name, "New") && receiver == "" {
		kind = SymbolConstructor
	}
	symbol := Symbol{
		File: w.facts.File, Package: w.facts.Package, Name: name, Kind: kind, Receiver: receiver,
		StartLine: w.line(decl.Pos()), EndLine: w.line(decl.End()),
		Signature: w.text(decl.Pos()), Exported: decl.Name.IsExported(),
		Doc: strings.TrimSpace(decl.Doc.Text()),
	}
	w.facts.Symbols = append(w.facts.Symbols, symbol)

	w.symbol, w.deadline, w.attempts, w.backoff = symbol.Qualified(), false, 0, false
	w.deadlineMS = 0
	if decl.Body == nil {
		return
	}
	// Two passes over the body. The first only looks for a deadline and a
	// retry configuration, because both are function-scoped facts that a call
	// earlier in the body still benefits from: `ctx, cancel :=
	// context.WithTimeout(...)` on line 10 covers the call on line 8 in no
	// sane program, but a reader asking "does this function bound its
	// dependency" means the function, not the statement order.
	w.scanRetryConfig(decl)
	ast.Inspect(decl.Body, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		callee := exprString(call.Fun)
		lowered := strings.ToLower(callee)
		if strings.Contains(lowered, "withtimeout") || strings.Contains(lowered, "withdeadline") ||
			strings.Contains(lowered, "setdeadline") {
			w.deadline = true
			// The longest deadline the function sets. A function that narrows
			// its context twice is bounded by the tighter one, but the claim
			// "the dependency exceeded the budget" has to hold against the
			// most generous budget in force to be worth making.
			if ms, ok := TimeoutHintMS(w.text(call.Pos())); ok && ms > w.deadlineMS {
				w.deadlineMS = ms
			}
		}
		return true
	})
	w.stmt(decl.Body, goCtx{})
	w.symbol = ""
}

// scanRetryConfig reads the function's own source for a retry count and a
// backoff.
//
// Over the text rather than the tree, because a retry policy is written a
// dozen ways — a constant, a struct field, a builder call, a config literal —
// and all of them say the same word. Matching the word is honest about what
// this is: a hint, reported with the line it came from.
func (w *goWalk) scanRetryConfig(decl *ast.FuncDecl) {
	start, end := w.line(decl.Pos()), w.line(decl.End())
	for i := start; i <= end && i-1 < len(w.lines); i++ {
		line := w.lines[i-1]
		if match := attemptsPattern.FindStringSubmatch(line); match != nil {
			if attempts, err := strconv.Atoi(match[1]); err == nil && attempts > w.attempts {
				w.attempts = attempts
			}
		}
		if HasBackoffHint(line) {
			w.backoff = true
		}
	}
}

func (w *goWalk) stmt(node ast.Node, ctx goCtx) {
	switch typed := node.(type) {
	case nil:
		return
	case *ast.BlockStmt:
		for _, inner := range typed.List {
			w.stmt(inner, ctx)
		}
	case *ast.ForStmt:
		inner := ctx
		inner.loops++
		w.expr(typed.Cond, ctx)
		w.stmt(typed.Body, inner)
	case *ast.RangeStmt:
		inner := ctx
		inner.loops++
		w.expr(typed.X, ctx)
		w.stmt(typed.Body, inner)
	case *ast.IfStmt:
		// `if err != nil` is Go's catch block: it is where a failure is
		// handled, swallowed or wrapped, and the two exception rules are
		// about exactly that.
		errCheck := isErrCheck(typed.Cond)
		inner := ctx
		if errCheck {
			inner.catch = true
			w.handler(typed)
		}
		w.stmt(typed.Init, ctx)
		w.expr(typed.Cond, ctx)
		w.stmt(typed.Body, inner)
		w.stmt(typed.Else, ctx)
	case *ast.GoStmt:
		inner := ctx
		inner.async = true
		w.expr(typed.Call, inner)
	case *ast.DeferStmt:
		w.expr(typed.Call, ctx)
	case *ast.SelectStmt:
		w.stmt(typed.Body, ctx)
	case *ast.SwitchStmt:
		w.stmt(typed.Body, ctx)
	case *ast.TypeSwitchStmt:
		w.stmt(typed.Body, ctx)
	case *ast.CaseClause:
		for _, inner := range typed.Body {
			w.stmt(inner, ctx)
		}
	case *ast.CommClause:
		for _, inner := range typed.Body {
			w.stmt(inner, ctx)
		}
	case *ast.LabeledStmt:
		w.stmt(typed.Stmt, ctx)
	case *ast.AssignStmt:
		for _, value := range typed.Rhs {
			w.expr(value, ctx)
		}
	case *ast.ExprStmt:
		w.expr(typed.X, ctx)
	case *ast.ReturnStmt:
		for _, value := range typed.Results {
			w.expr(value, ctx)
		}
	case *ast.FuncDecl:
		w.stmt(typed.Body, ctx)
	case ast.Stmt:
		ast.Inspect(typed, func(child ast.Node) bool {
			if call, ok := child.(*ast.CallExpr); ok {
				w.call(call, ctx)
				return false
			}
			return true
		})
	}
}

func (w *goWalk) expr(node ast.Expr, ctx goCtx) {
	if node == nil {
		return
	}
	switch typed := node.(type) {
	case *ast.CallExpr:
		w.call(typed, ctx)
	case *ast.FuncLit:
		// A closure passed to a pool, a handler or an errgroup runs later, and
		// often elsewhere; its calls still belong to the enclosing symbol.
		w.stmt(typed.Body, ctx)
	case *ast.BinaryExpr:
		w.expr(typed.X, ctx)
		w.expr(typed.Y, ctx)
	case *ast.UnaryExpr:
		w.expr(typed.X, ctx)
	case *ast.ParenExpr:
		w.expr(typed.X, ctx)
	}
}

func (w *goWalk) call(call *ast.CallExpr, ctx goCtx) {
	callee := exprString(call.Fun)
	for _, arg := range call.Args {
		w.expr(arg, ctx)
	}
	if callee == "" {
		return
	}
	line := w.line(call.Pos())
	text := w.text(call.Pos())
	kind := ClassifyCall(callee, text)
	if kind == CallTransaction {
		ctx.tx = true
	}
	if match := attemptsPattern.FindStringSubmatch(text); match != nil {
		attempts, _ := strconv.Atoi(match[1])
		if attempts > w.attempts {
			w.attempts = attempts
		}
	}
	if HasBackoffHint(text) {
		w.backoff = true
	}
	w.facts.Calls = append(w.facts.Calls, CallSite{
		File: w.facts.File, Line: line, Symbol: w.symbol, Callee: callee, Kind: kind, Text: text,
		LoopDepth: ctx.loops, InTransaction: ctx.tx || w.txScope(), InCatch: ctx.catch, InAsync: ctx.async,
		HasTimeout: w.deadline || HasTimeoutHint(text) || takesContext(call),
		TimeoutMS:  callTimeoutMS(text, w.deadlineMS),
	})
	w.route(call, callee, line)
}

// txScope reports whether the function opened a transaction anywhere. Go's
// `tx, err := db.Begin()` is followed by `defer tx.Rollback()` and the rest of
// the function body, so scoping the fact to the function is what matches how
// the code is actually written.
func (w *goWalk) txScope() bool {
	for _, call := range w.facts.Calls {
		if call.Symbol == w.symbol && call.Kind == CallTransaction {
			return true
		}
	}
	return false
}

// takesContext reports whether a context is threaded into the call. It is not
// proof of a deadline, but a call that takes no context cannot have one, and
// the distinction is what stops RULE-001 from flagging every Go HTTP client.
func takesContext(call *ast.CallExpr) bool {
	for _, arg := range call.Args {
		name := strings.ToLower(exprString(arg))
		if name == "ctx" || name == "context" || strings.HasPrefix(name, "ctx.") ||
			strings.HasPrefix(name, "context.") {
			return true
		}
	}
	return false
}

func (w *goWalk) handler(stmt *ast.IfStmt) {
	body := 0
	rethrows, logs := false, false
	if stmt.Body != nil {
		body = len(stmt.Body.List)
		ast.Inspect(stmt.Body, func(node ast.Node) bool {
			switch typed := node.(type) {
			case *ast.ReturnStmt:
				rethrows = true
			case *ast.CallExpr:
				lowered := strings.ToLower(exprString(typed.Fun))
				if strings.Contains(lowered, "log") || strings.Contains(lowered, "slog") ||
					strings.Contains(lowered, "error(") || strings.Contains(lowered, "warn") {
					logs = true
				}
				if strings.Contains(lowered, "panic") {
					rethrows = true
				}
			}
			return true
		})
	}
	w.facts.Handlers = append(w.facts.Handlers, Handler{
		File: w.facts.File, Line: w.line(stmt.Pos()), Symbol: w.symbol,
		Caught: "error", Broad: true, Body: body, Rethrows: rethrows, Logs: logs,
		Text: w.text(stmt.Pos()),
	})
}

var goRouteVerbs = map[string]string{
	"get": "GET", "post": "POST", "put": "PUT", "patch": "PATCH", "delete": "DELETE",
	"head": "HEAD", "options": "OPTIONS", "connect": "CONNECT", "trace": "TRACE",
}

// route recognises a route registration.
//
// Go has no single router, so the recogniser is structural rather than
// framework-specific: a call with a string literal that looks like a path, and
// a method taken either from the callee's own name (`r.Get`) or from an
// argument (`http.MethodGet`, `"POST"`, or a `"GET /path"` pattern as
// net/http itself accepts since 1.22).
func (w *goWalk) route(call *ast.CallExpr, callee string, line int) {
	base := callee
	if idx := strings.LastIndex(base, "."); idx >= 0 {
		base = base[idx+1:]
	}
	lowered := strings.ToLower(base)
	method, isVerb := goRouteVerbs[lowered]
	registrar := isVerb || lowered == "handle" || lowered == "handlefunc" || lowered == "route" ||
		lowered == "method" || lowered == "handler"
	if !registrar {
		return
	}
	path, ok := "", false
	for _, arg := range call.Args {
		literal, isLiteral := arg.(*ast.BasicLit)
		if !isLiteral || literal.Kind != token.STRING {
			if named := exprString(arg); strings.HasPrefix(named, "http.Method") {
				method = strings.ToUpper(strings.TrimPrefix(named, "http.Method"))
			}
			continue
		}
		value, err := strconv.Unquote(literal.Value)
		if err != nil {
			continue
		}
		if verb, rest, found := strings.Cut(value, " "); found && goRouteVerbs[strings.ToLower(verb)] != "" {
			// net/http's "GET /path" pattern form.
			method, value = strings.ToUpper(verb), rest
		}
		if strings.HasPrefix(value, "/") {
			path, ok = value, true
			continue
		}
		if upper := strings.ToUpper(value); goRouteVerbs[strings.ToLower(value)] != "" {
			method = upper
		}
	}
	if !ok {
		return
	}
	if method == "" {
		method = "*"
	}
	handler := ""
	if len(call.Args) > 0 {
		handler = exprString(call.Args[len(call.Args)-1])
	}
	w.facts.Routes = append(w.facts.Routes, Route{
		File: w.facts.File, Line: line, Method: method, Path: normalizeRoute(path),
		Handler: strings.TrimPrefix(handler, "s."), Controller: w.symbol,
	})
}

func (w *goWalk) noteFeature(importPath string) {
	lowered := strings.ToLower(importPath)
	for _, marker := range []string{"circuitbreaker", "gobreaker", "hystrix", "resilience"} {
		if strings.Contains(lowered, marker) {
			w.facts.Features.CircuitBreaker = true
		}
	}
	for _, marker := range []string{"redis", "memcache", "cache"} {
		if strings.Contains(lowered, marker) {
			w.facts.Features.Cache = true
		}
	}
}

func (w *goWalk) finish() {
	cached := map[string]bool{}
	for _, call := range w.facts.Calls {
		if call.Kind == CallCache {
			cached[call.Symbol] = true
		}
	}
	for i, call := range w.facts.Calls {
		if call.Kind != CallCache && cached[call.Symbol] {
			w.facts.Calls[i].Cached = true
		}
		if w.facts.Calls[i].Attempts == 0 {
			w.facts.Calls[i].Attempts = w.attempts
		}
		w.facts.Calls[i].HasBackoff = w.facts.Calls[i].HasBackoff || w.backoff
	}
}

// isErrCheck recognises `err != nil`.
func isErrCheck(cond ast.Expr) bool {
	binary, ok := cond.(*ast.BinaryExpr)
	if !ok || binary.Op != token.NEQ {
		return false
	}
	left := strings.ToLower(exprString(binary.X))
	return exprString(binary.Y) == "nil" && (left == "err" || strings.HasSuffix(left, "err") || strings.HasSuffix(left, "error"))
}

// exprString renders an expression as source-like text, for the few shapes a
// callee or an argument can take. Anything else renders empty, which callers
// treat as "not something to reason about".
func exprString(expr ast.Expr) string {
	switch typed := expr.(type) {
	case *ast.Ident:
		return typed.Name
	case *ast.SelectorExpr:
		prefix := exprString(typed.X)
		if prefix == "" {
			return typed.Sel.Name
		}
		return prefix + "." + typed.Sel.Name
	case *ast.StarExpr:
		return "*" + exprString(typed.X)
	case *ast.IndexExpr:
		return exprString(typed.X)
	case *ast.IndexListExpr:
		return exprString(typed.X)
	case *ast.CallExpr:
		return exprString(typed.Fun)
	case *ast.ParenExpr:
		return exprString(typed.X)
	case *ast.BasicLit:
		return typed.Value
	case *ast.FuncLit:
		return "func"
	default:
		return ""
	}
}
