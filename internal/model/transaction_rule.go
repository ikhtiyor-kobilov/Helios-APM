package model

import (
	"fmt"
	"strings"
	"time"
)

// TransactionRule takes transactions out of the business-transaction list.
//
// It is the half of a classic APM's transaction detection that an OpenTelemetry
// backend can honour: the SDK has already decided what a span is called, so
// the names cannot be changed here, but which of them count as something the
// business asked for can. A health check called every fifteen seconds is the
// usual case. It is the busiest transaction an application has, it is never
// what a customer did, and every page that ranks transactions by load puts it
// first.
//
// An excluded transaction is still measured. Its spans are stored, its
// service's numbers include it and its own page answers if asked by name: the
// rule changes what is listed and what health rules judge, not what is known.
type TransactionRule struct {
	ID int64 `json:"id"`
	// Service limits the rule to the transactions one service is the entry
	// point for. Empty is every service.
	Service string `json:"service"`
	// Pattern is matched against the transaction's name, the normalized one
	// the list shows. `*` stands for any run of characters and everything else
	// is literal, so `GET /api/health` is one transaction and `* /internal/*`
	// is every method on a path prefix.
	Pattern   string    `json:"pattern"`
	Note      string    `json:"note"`
	CreatedBy *int64    `json:"created_by,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// maxTransactionPattern bounds a pattern. A transaction name is a method and a
// route; anything longer than this is a pasted URL with a query string, which
// the normalized names never carry.
const maxTransactionPattern = 512

// Normalize trims what a form leaves behind.
func (r *TransactionRule) Normalize() {
	r.Service = strings.TrimSpace(r.Service)
	r.Pattern = strings.TrimSpace(r.Pattern)
	r.Note = strings.TrimSpace(r.Note)
}

// Validate refuses the rules that would do something nobody meant.
func (r TransactionRule) Validate() error {
	switch {
	case r.Pattern == "":
		return fmt.Errorf("%w: a rule needs a pattern", ErrInvalid)
	case len(r.Pattern) > maxTransactionPattern:
		return fmt.Errorf("%w: a pattern is at most %d characters", ErrInvalid, maxTransactionPattern)
	case strings.Trim(r.Pattern, "*") == "":
		// Every transaction there is. The list would go blank and every
		// transaction health rule with it, which is not what a person typing
		// `*` into a form was after.
		return fmt.Errorf("%w: a pattern of only * would exclude every transaction", ErrInvalid)
	}
	return nil
}

// LikePattern is the pattern as a SQL LIKE pattern: `*` becomes `%`, and the
// characters LIKE treats specially are escaped so they match themselves.
func (r TransactionRule) LikePattern() string {
	var b strings.Builder
	for _, c := range r.Pattern {
		switch c {
		case '*':
			b.WriteByte('%')
		case '%', '_', '\\':
			b.WriteByte('\\')
			b.WriteRune(c)
		default:
			b.WriteRune(c)
		}
	}
	return b.String()
}
