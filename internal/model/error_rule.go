package model

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// ErrorRule says that a kind of failure is not an error.
//
// It is a classic APM's error detection, the half an OpenTelemetry backend can
// honour. The SDK decides a span's status, and it decides by convention, not
// by what the application means: an HTTP client marks every 404 it receives
// as an error, so a service that looks a customer up and finds no one is red
// on the map, burns its objective and pages somebody — for doing its job. A
// validation exception thrown on bad input is the same story. A rule names
// that failure once, and from then on it is counted as what it is.
//
// Rules are applied by the collector, as spans arrive, and nowhere else: the
// status is what every rollup, the service graph, the tail sampler and every
// query count, so changing it in one place keeps them all in agreement. It is
// also why a rule works forward only: a span already stored keeps the status
// it was stored with. The span keeps a mark (ErrorRuleAttribute), so a trace
// still says that it failed and which rule decided it did not count.
type ErrorRule struct {
	ID int64 `json:"id"`
	// Service limits the rule to one service's spans. Empty is every service.
	Service string `json:"service"`
	// Kind is what Match is matched against; see the ErrorRule* constants.
	Kind  string `json:"kind"`
	Match string `json:"match"`
	// Message, for an exception rule, is text the exception's message must
	// contain, read from its root cause when the stack names one (`Caused
	// by: ...`), as a classic APM's "match condition for exception message".
	// Empty is any message.
	Message string `json:"message,omitempty"`
	Note    string `json:"note"`

	CreatedBy *int64    `json:"created_by,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

const (
	// ErrorRuleHTTPStatus matches the span's HTTP status: one code ("404")
	// or a class ("4xx", "5xx").
	ErrorRuleHTTPStatus = "http_status"
	// ErrorRuleException matches the type of the exceptions the span
	// recorded, with `*` for any run of characters ("*.ValidationError").
	ErrorRuleException = "exception"
)

// ErrorRuleAttribute is the span attribute that carries the ID of the rule
// that took a failure out of the error count.
const ErrorRuleAttribute = "helios.error.rule"

// maxErrorRuleMatch bounds a match. An exception type is a qualified class
// name; anything longer is a pasted stack trace.
const maxErrorRuleMatch = 256

// Normalize trims what a form leaves behind, and spells a status class one way.
func (r *ErrorRule) Normalize() {
	r.Service = strings.TrimSpace(r.Service)
	r.Kind = strings.TrimSpace(r.Kind)
	r.Match = strings.TrimSpace(r.Match)
	r.Message = strings.TrimSpace(r.Message)
	r.Note = strings.TrimSpace(r.Note)
	if r.Kind == ErrorRuleHTTPStatus {
		r.Match = strings.ToLower(r.Match)
	}
}

// Validate refuses the rules that would do something nobody meant.
func (r ErrorRule) Validate() error {
	switch {
	case r.Kind != ErrorRuleHTTPStatus && r.Kind != ErrorRuleException:
		return fmt.Errorf("%w: kind must be %q or %q", ErrInvalid, ErrorRuleHTTPStatus, ErrorRuleException)
	case r.Match == "":
		return fmt.Errorf("%w: a rule needs something to match", ErrInvalid)
	case len(r.Match) > maxErrorRuleMatch:
		return fmt.Errorf("%w: a match is at most %d characters", ErrInvalid, maxErrorRuleMatch)
	case len(r.Message) > maxErrorRuleMatch:
		return fmt.Errorf("%w: a message is at most %d characters", ErrInvalid, maxErrorRuleMatch)
	case r.Message != "" && r.Kind != ErrorRuleException:
		return fmt.Errorf("%w: only an exception rule has a message", ErrInvalid)
	}
	if r.Kind == ErrorRuleHTTPStatus {
		if _, _, ok := statusRange(r.Match); !ok {
			return fmt.Errorf("%w: an HTTP status is a code from 200 to 599 or a class such as 4xx", ErrInvalid)
		}
		return nil
	}
	if strings.Trim(r.Match, "*") == "" {
		// Every exception there is: the error rate would read zero for every
		// service that reports failures through exceptions, which is most.
		return fmt.Errorf("%w: a match of only * would hide every exception", ErrInvalid)
	}
	return nil
}

// statusRange reads "404" as [404, 404] and "4xx" as [400, 499]. 1xx is not a
// response a span ends with, so neither it nor a code below 200 is accepted.
func statusRange(match string) (lo, hi uint16, ok bool) {
	if len(match) == 3 && strings.HasSuffix(match, "xx") && match[0] >= '2' && match[0] <= '5' {
		base := uint16(match[0]-'0') * 100
		return base, base + 99, true
	}
	code, err := strconv.ParseUint(match, 10, 16)
	if err != nil || code < 200 || code > 599 {
		return 0, 0, false
	}
	return uint16(code), uint16(code), true
}

// ErrorRules is a rule set ready to be applied to spans as they arrive. The
// zero value is no rules.
type ErrorRules struct {
	rules []compiledErrorRule
}

type compiledErrorRule struct {
	id      int64
	service string
	kind    string
	lo, hi  uint16
	pattern string
	message string
}

// CompileErrorRules prepares rules for Match. A rule that does not validate
// is skipped rather than failing the set: the store refuses such rules, and
// one bad row must not switch every other rule off.
func CompileErrorRules(rules []ErrorRule) ErrorRules {
	out := ErrorRules{rules: make([]compiledErrorRule, 0, len(rules))}
	for _, r := range rules {
		r.Normalize()
		if r.Validate() != nil {
			continue
		}
		c := compiledErrorRule{id: r.ID, service: r.Service, kind: r.Kind, pattern: r.Match, message: r.Message}
		if r.Kind == ErrorRuleHTTPStatus {
			c.lo, c.hi, _ = statusRange(r.Match)
		}
		out.rules = append(out.rules, c)
	}
	return out
}

// Len is the number of rules in force.
func (rs ErrorRules) Len() int { return len(rs.rules) }

// Match returns the ID of the first rule that says this failed span's failure
// is not an error, or 0. A span that did not fail never matches.
//
// An exception rule matches only when every exception the span recorded
// matches it: a span that threw an expected exception and then an unexpected
// one failed because of the second.
func (rs ErrorRules) Match(span *Span) int64 {
	if len(rs.rules) == 0 || !(span.IsError() || span.HTTPStatusCode >= 500) {
		return 0
	}
	for _, r := range rs.rules {
		if r.service != "" && r.service != span.ServiceName {
			continue
		}
		switch r.kind {
		case ErrorRuleHTTPStatus:
			if span.HTTPStatusCode >= r.lo && span.HTTPStatusCode <= r.hi {
				return r.id
			}
		case ErrorRuleException:
			if everyException(span, r.pattern, r.message) {
				return r.id
			}
		}
	}
	return 0
}

func everyException(span *Span, pattern, message string) bool {
	seen := false
	for _, event := range span.Events {
		if event.Name != "exception" {
			continue
		}
		seen = true
		if !globMatch(pattern, event.Attributes["exception.type"]) {
			return false
		}
		if message != "" && !strings.Contains(rootMessage(event.Attributes), message) {
			return false
		}
	}
	return seen
}

// rootMessage is the message of an exception's root cause: the last `Caused
// by: Type: message` line of its stack, the way the JVM prints a chain, else
// the exception's own message. A classic APM matches a message condition
// against the root exception, because the wrapper's message is usually the
// cause's repeated or a generic "request failed".
func rootMessage(attrs map[string]string) string {
	root := attrs["exception.message"]
	for _, line := range strings.Split(attrs["exception.stacktrace"], "\n") {
		cause, ok := strings.CutPrefix(strings.TrimSpace(line), "Caused by: ")
		if !ok {
			continue
		}
		// `java.sql.SQLException: invalid format`: the message is after the
		// type; a cause with no message has none.
		if _, text, found := strings.Cut(cause, ": "); found {
			root = text
		} else {
			root = ""
		}
	}
	return root
}

// Apply reclassifies, in place, every span a rule matches: its status becomes
// unset and it carries the rule's ID. It returns how many it changed.
func (rs ErrorRules) Apply(spans []Span) int {
	if len(rs.rules) == 0 {
		return 0
	}
	changed := 0
	for i := range spans {
		id := rs.Match(&spans[i])
		if id == 0 {
			continue
		}
		spans[i].StatusCode = StatusUnset
		if spans[i].Attributes == nil {
			spans[i].Attributes = make(map[string]string, 1)
		}
		spans[i].Attributes[ErrorRuleAttribute] = strconv.FormatInt(id, 10)
		// A status Helios itself had counted (HTTPErrorRange) is not one any
		// more: the mark would say otherwise.
		delete(spans[i].Attributes, ErrorDetectedAttribute)
		changed++
	}
	return changed
}

// globMatch matches s against a pattern in which `*` is any run of
// characters and everything else is literal.
func globMatch(pattern, s string) bool {
	parts := strings.Split(pattern, "*")
	if len(parts) == 1 {
		return pattern == s
	}
	if !strings.HasPrefix(s, parts[0]) {
		return false
	}
	s = s[len(parts[0]):]
	last := parts[len(parts)-1]
	for _, part := range parts[1 : len(parts)-1] {
		i := strings.Index(s, part)
		if i < 0 {
			return false
		}
		s = s[i+len(part):]
	}
	return strings.HasSuffix(s, last)
}
