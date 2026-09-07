package code

import (
	"sort"
	"strings"
)

// The intermediate representation every parser produces and every consumer
// reads.
//
// It exists so that language support and analysis stay separable. A rule like
// "database query inside a loop" is one rule over CallSite.LoopDepth, not four
// language-specific rules; adding a language means adding a parser that fills
// these fields, and every rule, the call graph, the endpoint map and the
// hotspot engine work on it the same day.
//
// The IR is deliberately shallow. It is not an AST: it keeps what the analyses
// ask about — where a symbol starts and ends, what it calls, and the block
// context each call sits in — and throws away the rest, because holding whole
// syntax trees for a monorepo in memory is what makes an indexer unusable.

// SymbolKind is what a declaration is.
type SymbolKind string

const (
	SymbolFunction    SymbolKind = "function"
	SymbolMethod      SymbolKind = "method"
	SymbolClass       SymbolKind = "class"
	SymbolInterface   SymbolKind = "interface"
	SymbolConstructor SymbolKind = "constructor"
)

// Symbol is one declaration in a file.
type Symbol struct {
	File      string     `json:"file"`
	Package   string     `json:"package,omitempty"`
	Name      string     `json:"symbol"`
	Kind      SymbolKind `json:"symbol_type"`
	Receiver  string     `json:"receiver,omitempty"`
	StartLine int        `json:"start_line"`
	EndLine   int        `json:"end_line"`
	Signature string     `json:"signature,omitempty"`
	// Exported is a coarse visibility flag. It is the difference between a
	// function that can be called from another package — and so can be an
	// entry point a runtime frame lands on — and one that cannot.
	Exported bool `json:"exported"`
	// Async marks a symbol declared on an asynchronous path: `async fn`, a Go
	// goroutine entry point, a coroutine. RULE-008 needs it.
	Async bool   `json:"async,omitempty"`
	Doc   string `json:"doc,omitempty"`
}

// Qualified is the name relations and runtime mapping join on. A bare method
// name is ambiguous in every language that has more than one type.
func (s Symbol) Qualified() string {
	if s.Receiver != "" {
		return s.Receiver + "." + s.Name
	}
	return s.Name
}

// Contains reports whether a line falls inside the symbol's body. It is how a
// runtime line number becomes a function name.
func (s Symbol) Contains(line int) bool {
	return line >= s.StartLine && (s.EndLine == 0 || line <= s.EndLine)
}

// RelationType is what one symbol does to another.
type RelationType string

const (
	RelationCalls      RelationType = "calls"
	RelationImports    RelationType = "imports"
	RelationImplements RelationType = "implements"
	RelationContains   RelationType = "contains"
)

// Relation is one edge of the symbol graph.
type Relation struct {
	From string       `json:"source_symbol"`
	To   string       `json:"target_symbol"`
	Type RelationType `json:"relation_type"`
	File string       `json:"file,omitempty"`
	Line int          `json:"line,omitempty"`
}

// CallKind classifies what a call site talks to.
//
// The classification is by callee name, which is imprecise and known to be:
// a method called `query` on something that is not a database will be graded
// CallDatabase. That is the right trade — the alternative is type resolution
// across four languages — and it is why every rule finding carries the
// evidence line, so a reviewer can see the call it fired on.
type CallKind string

const (
	CallGeneric     CallKind = "generic"
	CallHTTP        CallKind = "http"
	CallDatabase    CallKind = "database"
	CallCache       CallKind = "cache"
	CallQueue       CallKind = "queue"
	CallLock        CallKind = "lock"
	CallSleep       CallKind = "sleep"
	CallBlocking    CallKind = "blocking"
	CallTransaction CallKind = "transaction"
	CallRetry       CallKind = "retry"
	CallAcquire     CallKind = "acquire"
	CallRelease     CallKind = "release"
)

// External reports whether the call leaves the process. These are the calls a
// timeout, a retry policy and a circuit breaker are about.
func (k CallKind) External() bool {
	switch k {
	case CallHTTP, CallDatabase, CallCache, CallQueue:
		return true
	default:
		return false
	}
}

// CallSite is one call, with the block context it was made in.
//
// The context fields are the whole reason this IR exists. Whether a query is
// inside a loop, whether an HTTP call is inside a transaction, whether a catch
// block swallows what it caught — none of that is visible in a call graph, and
// all of it is what separates a rule that finds real defects from a linter
// that finds function names.
type CallSite struct {
	File   string   `json:"file"`
	Line   int      `json:"line"`
	Symbol string   `json:"symbol"`
	Callee string   `json:"callee"`
	Kind   CallKind `json:"kind"`
	// Text is the source line, trimmed. It is the evidence a finding shows.
	Text string `json:"text,omitempty"`

	LoopDepth     int  `json:"loop_depth,omitempty"`
	InTransaction bool `json:"in_transaction,omitempty"`
	InCatch       bool `json:"in_catch,omitempty"`
	InAsync       bool `json:"in_async,omitempty"`
	// HasTimeout is set when a timeout, deadline or context with one is
	// visible at the call: an argument named like a timeout, a duration
	// literal, or a context derived from WithTimeout in the same symbol.
	HasTimeout bool `json:"has_timeout,omitempty"`
	// TimeoutMS is how long that timeout is, when the source states its unit.
	// Zero means unknown — either nothing bounds the call, or the budget is a
	// variable this parser cannot follow. It is never a guess: see
	// TimeoutHintMS for why a unitless number is left unread.
	TimeoutMS float64 `json:"timeout_ms,omitempty"`
	// HasBackoff and Attempts describe a retry configuration at or above the
	// call, for RULE-005 and RULE-006.
	HasBackoff bool `json:"has_backoff,omitempty"`
	Attempts   int  `json:"attempts,omitempty"`
	// Cached marks a call an obvious cache layer already fronts, so RULE-014
	// does not flag what is already cached.
	Cached bool `json:"cached,omitempty"`
}

// InLoop is the readable form of the depth, for rules that do not care how
// deeply nested the loop is.
func (c CallSite) InLoop() bool { return c.LoopDepth > 0 }

// Handler is a catch/except/rescue block, kept separately because two rules
// are about the block itself rather than the calls inside it.
type Handler struct {
	File   string `json:"file"`
	Line   int    `json:"line"`
	Symbol string `json:"symbol"`
	// Caught is the exception type as written: "Exception", "error", "*".
	Caught string `json:"caught"`
	// Broad is set when the block catches everything.
	Broad bool `json:"broad"`
	// Body is how many statements the block holds, and Rethrows/Logs whether
	// it does either. A broad catch that rethrows is defensible; an empty one
	// is RULE-012.
	Body     int    `json:"body"`
	Rethrows bool   `json:"rethrows"`
	Logs     bool   `json:"logs"`
	Text     string `json:"text,omitempty"`
}

// Import is one import edge, kept at file granularity because that is the
// granularity every language agrees on.
type Import struct {
	File string `json:"file"`
	Path string `json:"path"`
	Line int    `json:"line"`
}

// Route is an HTTP route registration found in source.
//
// It is the bridge from `POST /api/orders`, which is all a span knows, to a
// handler symbol, which is where reading the code starts.
type Route struct {
	File    string `json:"file"`
	Line    int    `json:"line"`
	Method  string `json:"method"`
	Path    string `json:"route"`
	Handler string `json:"handler"`
	// Controller is the enclosing class or receiver, when the framework
	// declares routes on one (Spring, NestJS, Rails-style controllers).
	Controller string `json:"controller,omitempty"`
}

// FileFacts is everything one parsed file contributes.
type FileFacts struct {
	File     string   `json:"file"`
	Language Language `json:"language"`
	Package  string   `json:"package,omitempty"`
	Lines    int      `json:"lines"`

	// Features are file-level facts two rules ask about: whether a circuit
	// breaker and a cache layer exist anywhere in the file. They are file-
	// scoped because that is the honest granularity — a breaker configured in
	// the constructor protects calls made in every method below it.
	Features Features `json:"features,omitzero"`

	Symbols  []Symbol   `json:"symbols,omitempty"`
	Calls    []CallSite `json:"calls,omitempty"`
	Handlers []Handler  `json:"handlers,omitempty"`
	Imports  []Import   `json:"imports,omitempty"`
	Routes   []Route    `json:"routes,omitempty"`
}

// Features are the file-level capabilities the rule engine checks before it
// accuses a file of missing one.
type Features struct {
	CircuitBreaker bool `json:"circuit_breaker,omitempty"`
	Cache          bool `json:"cache,omitempty"`
	Async          bool `json:"async,omitempty"`
}

// SymbolAt returns the innermost symbol containing a line.
//
// Innermost, not first: a method inside a class matches both, and the answer a
// stack frame wants is the method.
func (f FileFacts) SymbolAt(line int) (Symbol, bool) {
	best := Symbol{}
	found := false
	for _, symbol := range f.Symbols {
		if !symbol.Contains(line) {
			continue
		}
		if !found || symbol.StartLine > best.StartLine {
			best, found = symbol, true
		}
	}
	return best, found
}

// Relations derives the symbol graph edges this file contributes.
func (f FileFacts) Relations() []Relation {
	relations := make([]Relation, 0, len(f.Calls)+len(f.Imports))
	seen := map[Relation]struct{}{}
	add := func(rel Relation) {
		key := rel
		key.Line = 0
		if _, dup := seen[key]; dup {
			return
		}
		seen[key] = struct{}{}
		relations = append(relations, rel)
	}
	for _, call := range f.Calls {
		if call.Symbol == "" || call.Callee == "" {
			continue
		}
		add(Relation{From: call.Symbol, To: call.Callee, Type: RelationCalls, File: f.File, Line: call.Line})
	}
	for _, symbol := range f.Symbols {
		if symbol.Receiver != "" {
			add(Relation{From: symbol.Receiver, To: symbol.Qualified(), Type: RelationContains, File: f.File, Line: symbol.StartLine})
		}
	}
	for _, imported := range f.Imports {
		add(Relation{From: f.File, To: imported.Path, Type: RelationImports, File: f.File, Line: imported.Line})
	}
	sort.SliceStable(relations, func(i, j int) bool {
		if relations[i].From != relations[j].From {
			return relations[i].From < relations[j].From
		}
		if relations[i].Type != relations[j].Type {
			return relations[i].Type < relations[j].Type
		}
		return relations[i].To < relations[j].To
	})
	return relations
}

// classifyCall grades a callee by name.
//
// The tables are substring matches on a lowercased callee, ordered so the more
// specific kind wins: `beginTransaction` is a transaction rather than a
// database call, and `redis.Get` is a cache rather than a generic get.
var callPatterns = []struct {
	kind     CallKind
	patterns []string
}{
	{CallTransaction, []string{"begintransaction", "begintx", "starttransaction", "transaction(", ".begin(", "settransaction", "@transactional"}},
	{CallRetry, []string{"retry", "backoff", "withretries", "resilience", "circuitbreaker"}},
	{CallCache, []string{"redis", "memcache", "cache.", "cacheget", "cacheput", "getcached", "jedis", "ioredis"}},
	{CallQueue, []string{"kafka", "rabbit", "amqp", "sqs", "pubsub", "publish(", "consume(", "producer.", "consumer.", "nats"}},
	{CallHTTP, []string{"http.", "httpclient", "resttemplate", "webclient", "fetch(", "axios", "requests.", "urlopen", ".get(url", "okhttp", "grpc", "client.do", "client.call", "client.send", "client.execute", "client.post", "client.get"}},
	{CallDatabase, []string{"query", "exec(", "execute(", "prepare(", "findall", "findone", "save(", "insert", "update(", "delete(", "select(", "repository.", ".sql", "cursor.", "session.", "gorm", "sqlx", "mongo", "collection."}},
	{CallLock, []string{"lock(", "mutex", "acquire(", "semaphore", "synchronized"}},
	{CallSleep, []string{"sleep", "delay(", "wait("}},
	{CallBlocking, []string{".join(", "await(", ".get()", "future.get", "block(", "runblocking", "readfully", "getsync"}},
	{CallRelease, []string{"close(", "release(", "unlock(", "shutdown(", "disconnect("}},
	{CallAcquire, []string{"open(", "connect(", "getconnection", "dial(", "checkout("}},
}

// ClassifyCall grades a call site's callee. Exported because the parsers and
// the tests both need exactly one answer to "what kind of call is this".
func ClassifyCall(callee, line string) CallKind {
	haystack := strings.ToLower(callee)
	if line != "" {
		haystack += " " + strings.ToLower(line)
	}
	for _, entry := range callPatterns {
		for _, pattern := range entry.patterns {
			if strings.Contains(haystack, pattern) {
				return entry.kind
			}
		}
	}
	return CallGeneric
}

// timeoutHints are the tokens that make a call's timeout explicit. A duration
// literal counts: `execute(request, 3000)` is the example the product spec
// itself uses for a fixed timeout.
var timeoutHints = []string{
	"timeout", "deadline", "withtimeout", "ctx,", "context.withtimeout",
	"settimeout", "readtimeout", "connecttimeout", "expires", "ttl",
	"time.second", "time.millisecond", "duration.of", "abortsignal",
}

// HasTimeoutHint reports whether the source line makes a timeout explicit.
func HasTimeoutHint(line string) bool {
	lowered := strings.ToLower(line)
	for _, hint := range timeoutHints {
		if strings.Contains(lowered, hint) {
			return true
		}
	}
	return false
}

// HasBackoffHint reports whether a retry configuration mentions a wait between
// attempts. A retry loop with no backoff is RULE-005, and is how a struggling
// dependency is turned into a dead one.
func HasBackoffHint(line string) bool {
	lowered := strings.ToLower(line)
	for _, hint := range []string{"backoff", "sleep", "delay", "jitter", "waitduration", "interval"} {
		if strings.Contains(lowered, hint) {
			return true
		}
	}
	return false
}
