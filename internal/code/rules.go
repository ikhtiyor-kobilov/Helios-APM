package code

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
)

// The static rule engine: RULE-001 … RULE-014 of the product spec.
//
// Every rule is a pure function of FileFacts. That is what makes the output
// reproducible — the same commit produces the same findings, byte for byte,
// on any machine — and it is what lets a finding be stored, diffed between
// commits, and joined against runtime evidence by (rule, file, line).
//
// The rules are deliberately conservative about severity. A static finding is
// not an incident: a repository can carry a hundred unbounded HTTP calls and
// be perfectly healthy. Findings become interesting when Combine intersects
// them with runtime evidence at the same location, and the severities here are
// chosen so that intersection, not the finding alone, is what escalates.

// Severity is how bad a rule considers its own finding. It is declared by the
// rule, unlike the computed anomaly severities elsewhere in the platform.
type Severity string

const (
	SeverityInfo     Severity = "info"
	SeverityLow      Severity = "low"
	SeverityMedium   Severity = "medium"
	SeverityHigh     Severity = "high"
	SeverityCritical Severity = "critical"
)

var severityRank = map[Severity]int{
	SeverityInfo: 0, SeverityLow: 1, SeverityMedium: 2, SeverityHigh: 3, SeverityCritical: 4,
}

// AtLeast reports whether the severity is at or above a floor.
func (s Severity) AtLeast(floor Severity) bool { return severityRank[s] >= severityRank[floor] }

// Finding is one rule result, in the shape section 27 of the product spec
// asks for.
type Finding struct {
	// ID is stable across runs: the same defect at the same place keeps its
	// identity between two indexed commits, which is what makes "this finding
	// is new since the deploy" answerable.
	ID     string `json:"id"`
	RuleID string `json:"rule_id"`
	Rule   string `json:"rule"`

	Severity Severity `json:"severity"`
	File     string   `json:"file"`
	Line     int      `json:"line"`
	Function string   `json:"function,omitempty"`

	Evidence       string `json:"evidence"`
	Explanation    string `json:"explanation"`
	Recommendation string `json:"recommendation"`
}

func newFinding(rule *Rule, file string, line int, function, evidence string) Finding {
	sum := sha256.Sum256([]byte(rule.ID + "|" + file + "|" + function + "|" + fmt.Sprint(line)))
	return Finding{
		ID:             hex.EncodeToString(sum[:8]),
		RuleID:         rule.ID,
		Rule:           rule.Title,
		Severity:       rule.Severity,
		File:           file,
		Line:           line,
		Function:       function,
		Evidence:       truncate(evidence, 240),
		Explanation:    rule.Explanation,
		Recommendation: rule.Recommendation,
	}
}

// FindingFilter bounds a findings query.
type FindingFilter struct {
	RepositoryID int64
	RuleID       string
	File         string
	Limit        int
}

// Rule is one deterministic code rule.
type Rule struct {
	ID             string   `json:"rule_id"`
	Title          string   `json:"title"`
	Severity       Severity `json:"severity"`
	Explanation    string   `json:"explanation"`
	Recommendation string   `json:"recommendation"`
	// Enabled is the configurable switch. A rule that fires constantly in one
	// codebase's idiom has to be turnable off, or the whole engine gets
	// ignored along with it.
	Enabled bool `json:"enabled"`

	eval func(facts FileFacts, cfg RuleConfig, rule *Rule) []Finding
}

// RuleConfig is the configurable part of the engine.
type RuleConfig struct {
	// Rules is the rule set, keyed by id, with severity and enablement
	// already resolved.
	Rules map[string]*Rule
	// MaxRetryAttempts is where RULE-006 starts calling a retry count
	// excessive. Five attempts against a dependency that is already failing is
	// a retry storm with extra steps.
	MaxRetryAttempts int
	// MinExternalCallsForBreaker keeps RULE-009 off files that make a single
	// incidental outbound call.
	MinExternalCallsForBreaker int
}

// DefaultRuleConfig returns the shipped rule set.
func DefaultRuleConfig() RuleConfig {
	cfg := RuleConfig{
		Rules:                      map[string]*Rule{},
		MaxRetryAttempts:           5,
		MinExternalCallsForBreaker: 2,
	}
	for _, rule := range defaultRules() {
		copied := rule
		cfg.Rules[rule.ID] = &copied
	}
	return cfg
}

// Disable turns a rule off. Returns false when the id is unknown, so a typo in
// a settings payload is reported rather than silently accepted.
func (c RuleConfig) Disable(ruleID string) bool {
	rule, ok := c.Rules[ruleID]
	if !ok {
		return false
	}
	rule.Enabled = false
	return true
}

// SetSeverity overrides a rule's severity.
func (c RuleConfig) SetSeverity(ruleID string, severity Severity) bool {
	rule, ok := c.Rules[ruleID]
	if !ok {
		return false
	}
	if _, valid := severityRank[severity]; !valid {
		return false
	}
	rule.Severity = severity
	return true
}

// Analyze runs every enabled rule over one file's facts.
func Analyze(facts FileFacts, cfg RuleConfig) []Finding {
	if cfg.Rules == nil {
		cfg = DefaultRuleConfig()
	}
	findings := []Finding{}
	ids := make([]string, 0, len(cfg.Rules))
	for id := range cfg.Rules {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		rule := cfg.Rules[id]
		if !rule.Enabled || rule.eval == nil {
			continue
		}
		findings = append(findings, rule.eval(facts, cfg, rule)...)
	}
	sort.SliceStable(findings, func(i, j int) bool {
		if findings[i].File != findings[j].File {
			return findings[i].File < findings[j].File
		}
		if findings[i].Line != findings[j].Line {
			return findings[i].Line < findings[j].Line
		}
		return findings[i].RuleID < findings[j].RuleID
	})
	return findings
}

func defaultRules() []Rule {
	return []Rule{
		{
			ID: "RULE-001", Title: "HTTP call without explicit timeout", Severity: SeverityHigh, Enabled: true,
			Explanation:    "An outbound HTTP call with no deadline inherits the client default, which in most libraries is no timeout at all. One slow dependency then holds a request thread until the caller gives up, and the caller's caller after that.",
			Recommendation: "Pass a context with a deadline, or configure a connect and read timeout on the client used here.",
			eval: func(facts FileFacts, cfg RuleConfig, rule *Rule) []Finding {
				var findings []Finding
				for _, call := range facts.Calls {
					if call.Kind == CallHTTP && !call.HasTimeout {
						findings = append(findings, newFinding(rule, call.File, call.Line, call.Symbol, call.Text))
					}
				}
				return findings
			},
		},
		{
			ID: "RULE-002", Title: "HTTP call inside a database transaction", Severity: SeverityHigh, Enabled: true,
			Explanation:    "The transaction stays open for as long as the remote call takes, so a slow dependency turns into held row locks and a connection that cannot be returned to the pool. This is the usual path from a third-party slowdown to a database outage.",
			Recommendation: "Move the remote call outside the transaction, or commit before calling and compensate on failure.",
			eval: func(facts FileFacts, cfg RuleConfig, rule *Rule) []Finding {
				var findings []Finding
				for _, call := range facts.Calls {
					if call.Kind == CallHTTP && call.InTransaction {
						findings = append(findings, newFinding(rule, call.File, call.Line, call.Symbol, call.Text))
					}
				}
				return findings
			},
		},
		{
			ID: "RULE-003", Title: "Possible N+1 database query", Severity: SeverityMedium, Enabled: true,
			Explanation:    "A query runs inside a loop in a function that has already queried once. That is the shape of an N+1: one query returns a collection and the body queries again per element, so the cost scales with the result set rather than the request.",
			Recommendation: "Fetch the related rows in one query, or batch the per-element lookups.",
			eval: func(facts FileFacts, cfg RuleConfig, rule *Rule) []Finding {
				outer := map[string]bool{}
				for _, call := range facts.Calls {
					if call.Kind == CallDatabase && call.LoopDepth == 0 {
						outer[call.Symbol] = true
					}
				}
				var findings []Finding
				for _, call := range facts.Calls {
					if call.Kind == CallDatabase && call.InLoop() && outer[call.Symbol] {
						findings = append(findings, newFinding(rule, call.File, call.Line, call.Symbol, call.Text))
					}
				}
				return findings
			},
		},
		{
			ID: "RULE-004", Title: "Resource acquired without an obvious release", Severity: SeverityMedium, Enabled: true,
			Explanation:    "A connection, file or lock is acquired in this function and nothing in it releases one. Under a failure path the resource leaks, and pool exhaustion arrives minutes later with no obvious cause.",
			Recommendation: "Release on every path — defer, try/finally, a with block, or a using statement.",
			eval: func(facts FileFacts, cfg RuleConfig, rule *Rule) []Finding {
				released := map[string]bool{}
				for _, call := range facts.Calls {
					if call.Kind == CallRelease {
						released[call.Symbol] = true
					}
				}
				var findings []Finding
				for _, call := range facts.Calls {
					if call.Kind == CallAcquire && !released[call.Symbol] {
						findings = append(findings, newFinding(rule, call.File, call.Line, call.Symbol, call.Text))
					}
				}
				return findings
			},
		},
		{
			ID: "RULE-005", Title: "Retry without backoff", Severity: SeverityHigh, Enabled: true,
			Explanation:    "Retries are configured here with no wait between attempts. Against a dependency that is already saturated, immediate retries multiply the load exactly when it can least absorb it, which is how a slowdown becomes an outage.",
			Recommendation: "Add exponential backoff with jitter, and a cap on total attempts.",
			eval: func(facts FileFacts, cfg RuleConfig, rule *Rule) []Finding {
				var findings []Finding
				seen := map[string]bool{}
				for _, call := range facts.Calls {
					if call.Attempts <= 1 || call.HasBackoff || !call.Kind.External() || seen[call.Symbol] {
						continue
					}
					seen[call.Symbol] = true
					findings = append(findings, newFinding(rule, call.File, call.Line, call.Symbol, call.Text))
				}
				return findings
			},
		},
		{
			ID: "RULE-006", Title: "Excessive retry configuration", Severity: SeverityMedium, Enabled: true,
			Explanation:    "The configured attempt count multiplies both the load on the dependency and the latency the caller sees before it is told anything failed.",
			Recommendation: "Lower the attempt count and let the caller — or a circuit breaker — decide what to do after the first few failures.",
			eval: func(facts FileFacts, cfg RuleConfig, rule *Rule) []Finding {
				var findings []Finding
				seen := map[string]bool{}
				for _, call := range facts.Calls {
					if call.Attempts <= cfg.MaxRetryAttempts || seen[call.Symbol] {
						continue
					}
					seen[call.Symbol] = true
					findings = append(findings, newFinding(rule, call.File, call.Line, call.Symbol, call.Text))
				}
				return findings
			},
		},
		{
			ID: "RULE-007", Title: "Database query inside a loop", Severity: SeverityMedium, Enabled: true,
			Explanation:    "Each iteration pays a full round trip. The function's latency is then a function of the collection size, which is exactly the kind of cost that stays invisible until production data grows.",
			Recommendation: "Batch the query, or move it out of the loop.",
			eval: func(facts FileFacts, cfg RuleConfig, rule *Rule) []Finding {
				var findings []Finding
				for _, call := range facts.Calls {
					if call.Kind == CallDatabase && call.InLoop() {
						findings = append(findings, newFinding(rule, call.File, call.Line, call.Symbol, call.Text))
					}
				}
				return findings
			},
		},
		{
			ID: "RULE-008", Title: "Blocking call on an asynchronous path", Severity: SeverityHigh, Enabled: true,
			Explanation:    "A blocking wait inside asynchronous code holds the executor thread rather than yielding it. A handful of these exhaust an event loop or a worker pool, and every unrelated request queued behind them slows down with no error to point at.",
			Recommendation: "Use the asynchronous form of the call, or move the blocking work to a dedicated pool.",
			eval: func(facts FileFacts, cfg RuleConfig, rule *Rule) []Finding {
				var findings []Finding
				for _, call := range facts.Calls {
					if (call.Kind == CallBlocking || call.Kind == CallSleep || call.Kind == CallLock) && call.InAsync {
						findings = append(findings, newFinding(rule, call.File, call.Line, call.Symbol, call.Text))
					}
				}
				return findings
			},
		},
		{
			ID: "RULE-009", Title: "External dependency without a circuit breaker", Severity: SeverityLow, Enabled: true,
			Explanation:    "This file calls out of the process repeatedly and nothing in it can stop calling when the dependency is down. Without a breaker every request keeps paying the full timeout, which is how one failing dependency consumes the caller's whole capacity.",
			Recommendation: "Wrap the client in a circuit breaker, or add a failure-rate cutoff that fails fast while the dependency is unhealthy.",
			eval: func(facts FileFacts, cfg RuleConfig, rule *Rule) []Finding {
				if facts.Features.CircuitBreaker {
					return nil
				}
				external := 0
				first := CallSite{}
				for _, call := range facts.Calls {
					if !call.Kind.External() {
						continue
					}
					if external == 0 {
						first = call
					}
					external++
				}
				if external < cfg.MinExternalCallsForBreaker {
					return nil
				}
				return []Finding{newFinding(rule, facts.File, first.Line, first.Symbol, first.Text)}
			},
		},
		{
			ID: "RULE-010", Title: "Potentially unbounded queue consumption", Severity: SeverityMedium, Enabled: true,
			Explanation:    "A consumer polls in a loop with no batch size or limit in sight. When the queue is backed up, the loop takes everything it can and the consumer's memory and downstream calls scale with the backlog rather than with capacity.",
			Recommendation: "Bound the batch size, and apply backpressure when the downstream cannot keep up.",
			eval: func(facts FileFacts, cfg RuleConfig, rule *Rule) []Finding {
				var findings []Finding
				for _, call := range facts.Calls {
					if call.Kind != CallQueue || !call.InLoop() {
						continue
					}
					lowered := strings.ToLower(call.Text)
					if !strings.Contains(lowered, "consume") && !strings.Contains(lowered, "poll") &&
						!strings.Contains(lowered, "receive") && !strings.Contains(lowered, "read") {
						continue
					}
					if strings.Contains(lowered, "limit") || strings.Contains(lowered, "batch") ||
						strings.Contains(lowered, "max") {
						continue
					}
					findings = append(findings, newFinding(rule, call.File, call.Line, call.Symbol, call.Text))
				}
				return findings
			},
		},
		{
			ID: "RULE-011", Title: "Expensive operation on a request-critical path", Severity: SeverityMedium, Enabled: true,
			Explanation:    "A sleep, a lock or a blocking wait sits inside a function that serves an HTTP route. Every request pays it, and it will show up as a latency floor no amount of scaling removes.",
			Recommendation: "Move the work off the request path — a queue, a background job, or a cache.",
			eval: func(facts FileFacts, cfg RuleConfig, rule *Rule) []Finding {
				handlers := map[string]bool{}
				for _, route := range facts.Routes {
					if route.Handler != "" {
						handlers[route.Handler] = true
					}
				}
				if len(handlers) == 0 {
					return nil
				}
				var findings []Finding
				for _, call := range facts.Calls {
					if !handlers[call.Symbol] {
						continue
					}
					if call.Kind == CallSleep || call.Kind == CallLock || call.Kind == CallBlocking {
						findings = append(findings, newFinding(rule, call.File, call.Line, call.Symbol, call.Text))
					}
				}
				return findings
			},
		},
		{
			ID: "RULE-012", Title: "Exception swallowed", Severity: SeverityHigh, Enabled: true,
			Explanation:    "The failure is caught and then neither logged nor propagated. The request continues as though it succeeded, and the incident that follows has no first bad event to find because nothing recorded one.",
			Recommendation: "Log the error with its context, or return it. An intentionally ignored error deserves a comment saying why.",
			eval: func(facts FileFacts, cfg RuleConfig, rule *Rule) []Finding {
				var findings []Finding
				for _, handler := range facts.Handlers {
					if handler.Body == 0 && !handler.Rethrows && !handler.Logs {
						findings = append(findings, newFinding(rule, handler.File, handler.Line, handler.Symbol, handler.Text))
					}
				}
				return findings
			},
		},
		{
			ID: "RULE-013", Title: "Broad exception handling hides the root failure", Severity: SeverityMedium, Enabled: true,
			Explanation:    "Catching everything and continuing turns a timeout, a serialization failure and a bug into the same outcome. The root cause is then unrecoverable from telemetry, because the distinction was thrown away here.",
			Recommendation: "Catch the specific failures this code can handle and let the rest propagate.",
			eval: func(facts FileFacts, cfg RuleConfig, rule *Rule) []Finding {
				var findings []Finding
				for _, handler := range facts.Handlers {
					if handler.Broad && handler.Body > 0 && !handler.Rethrows {
						findings = append(findings, newFinding(rule, handler.File, handler.Line, handler.Symbol, handler.Text))
					}
				}
				return findings
			},
		},
		{
			ID: "RULE-014", Title: "Repeated dependency call with a cache available", Severity: SeverityLow, Enabled: true,
			Explanation:    "The call goes out of the process on every iteration in a file that already has a cache layer. The dependency absorbs traffic proportional to the loop rather than to the distinct keys.",
			Recommendation: "Cache the lookup, or hoist it out of the loop when the key does not change.",
			eval: func(facts FileFacts, cfg RuleConfig, rule *Rule) []Finding {
				if !facts.Features.Cache {
					return nil
				}
				var findings []Finding
				for _, call := range facts.Calls {
					if call.Kind.External() && call.InLoop() && !call.Cached && call.Kind != CallCache {
						findings = append(findings, newFinding(rule, call.File, call.Line, call.Symbol, call.Text))
					}
				}
				return findings
			},
		},
	}
}

func truncate(in string, limit int) string {
	in = strings.TrimSpace(in)
	if len(in) <= limit {
		return in
	}
	return in[:limit] + "…"
}
