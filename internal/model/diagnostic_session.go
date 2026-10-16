package model

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// DiagnosticSession keeps every trace of one business transaction for a few
// minutes.
//
// The tail sampler keeps what is unusual — errors, the slow tail, the rare —
// and a share of the rest. That is the right default and the wrong one for
// the hour somebody is chasing a complaint about one transaction: the trace
// they need is an ordinary-looking one the coin dropped. a classic APM calls the
// answer a diagnostic session; here it is a sampler policy that, for a
// bounded window, keeps every trace whose entry point is that transaction,
// whatever the budget says.
//
// It has an end on purpose. A session that could run forever is a sampling
// switch nobody turns back off, and the budget it overrides is what keeps the
// pipeline inside its capacity.
type DiagnosticSession struct {
	ID int64 `json:"id"`
	// Service and Transaction name the entry point as the transaction list
	// does: Transaction is the normalized name (TransactionName).
	Service     string `json:"service"`
	Transaction string `json:"transaction"`
	// Minutes is how long it runs, asked for on creation.
	Minutes int    `json:"minutes,omitempty"`
	Note    string `json:"note"`

	StartsAt  time.Time `json:"starts_at"`
	EndsAt    time.Time `json:"ends_at"`
	CreatedBy *int64    `json:"created_by,omitempty"`
}

// MaxDiagnosticMinutes bounds a session. An hour covers a reproduction and a
// fix; longer is a request to turn sampling off, which is a setting.
const MaxDiagnosticMinutes = 60

// Normalize trims what a form leaves behind.
func (s *DiagnosticSession) Normalize() {
	s.Service = strings.TrimSpace(s.Service)
	s.Transaction = strings.TrimSpace(s.Transaction)
	s.Note = strings.TrimSpace(s.Note)
}

// Validate refuses a session that names nothing or would not end.
func (s DiagnosticSession) Validate() error {
	switch {
	case s.Service == "":
		return fmt.Errorf("%w: a session needs a service", ErrInvalid)
	case s.Transaction == "":
		return fmt.Errorf("%w: a session needs a transaction", ErrInvalid)
	case len(s.Transaction) > 512:
		return fmt.Errorf("%w: a transaction name is at most 512 characters", ErrInvalid)
	case s.Minutes < 1 || s.Minutes > MaxDiagnosticMinutes:
		return fmt.Errorf("%w: a session runs from 1 to %d minutes", ErrInvalid, MaxDiagnosticMinutes)
	}
	return nil
}

// ActiveAt reports whether the session is running at t: from its start, up to
// but not including its end.
func (s DiagnosticSession) ActiveAt(t time.Time) bool {
	return !t.Before(s.StartsAt) && t.Before(s.EndsAt)
}

var (
	idSegment    = regexp.MustCompile(`^[0-9]+$`)
	uuidSegment  = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	hashSegment  = regexp.MustCompile(`^[0-9a-fA-F]{16,}$`)
	emailSegment = regexp.MustCompile(`^[^@/ ]+@[^@/ ]+[.][^@/ ]+$`)
)

// TransactionName collapses the identifiers out of an entry span's name, the
// way the transaction list names it: `GET /orders/8412` is `GET /orders/{id}`.
//
// It is the Go copy of clickhouse.transactionNameExpr (and of migration 012,
// which names the rollup's rows), segment by segment and in the same order;
// the three must agree, or a session started from the list matches nothing
// the list shows.
func TransactionName(name string) string {
	parts := strings.Split(name, "/")
	for i, part := range parts {
		switch {
		case idSegment.MatchString(part):
			parts[i] = "{id}"
		case uuidSegment.MatchString(part):
			parts[i] = "{uuid}"
		case hashSegment.MatchString(part):
			parts[i] = "{hash}"
		case emailSegment.MatchString(part):
			parts[i] = "{email}"
		}
	}
	return strings.Join(parts, "/")
}
