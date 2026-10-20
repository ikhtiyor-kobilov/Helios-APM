package clickhouse

import (
	"context"
	"errors"
	"fmt"

	ch "github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"

	"github.com/helios-io/helios/internal/model"
)

// The read budget: how many rows one API query may read before ClickHouse
// stops it.
//
// max_execution_time already bounds how long a query runs, but time is a
// poor budget on a shared server: the same scan takes two seconds on a quiet
// afternoon and thirty during an incident, which is exactly when an operator
// widens the window to a week and the whole console slows down with it. A
// row budget is the same answer whatever the load. It is applied to the API's
// reads only — never to the collector's inserts or the views they trigger —
// and a query over it fails with a sentence that says to narrow it, not a 500.

// ClickHouse exception codes the API answers as a budget rather than a fault.
const (
	codeTooManyRows     = 158 // TOO_MANY_ROWS: max_rows_to_read
	codeTimeoutExceeded = 159 // TIMEOUT_EXCEEDED: max_execution_time
	codeTooManyBytes    = 307 // TOO_MANY_BYTES: max_bytes_to_read
)

// WithReadBudget returns the same queries with every read capped at rows.
// Zero leaves reads unbounded, which is what the integration tests use.
func (q *Queries) WithReadBudget(rows uint64) *Queries {
	if rows == 0 {
		return q
	}
	return &Queries{client: &Client{
		Conn:     budgetConn{Conn: q.client.Conn, settings: ch.Settings{"max_rows_to_read": rows, "read_overflow_mode": "throw"}},
		Database: q.client.Database,
	}}
}

// budgetConn adds the budget to every read and classifies what comes back.
// Writes pass through untouched.
type budgetConn struct {
	driver.Conn
	settings ch.Settings
}

func (c budgetConn) ctx(ctx context.Context) context.Context {
	return ch.Context(ctx, ch.WithSettings(c.settings))
}

func (c budgetConn) Query(ctx context.Context, query string, args ...any) (driver.Rows, error) {
	rows, err := c.Conn.Query(c.ctx(ctx), query, args...)
	if err != nil {
		return nil, classify(err)
	}
	return budgetRows{Rows: rows}, nil
}

func (c budgetConn) QueryRow(ctx context.Context, query string, args ...any) driver.Row {
	return budgetRow{Row: c.Conn.QueryRow(c.ctx(ctx), query, args...)}
}

func (c budgetConn) Select(ctx context.Context, dest any, query string, args ...any) error {
	return classify(c.Conn.Select(c.ctx(ctx), dest, query, args...))
}

type budgetRows struct{ driver.Rows }

func (r budgetRows) Err() error { return classify(r.Rows.Err()) }

type budgetRow struct{ driver.Row }

func (r budgetRow) Err() error             { return classify(r.Row.Err()) }
func (r budgetRow) Scan(dest ...any) error { return classify(r.Row.Scan(dest...)) }

// classify turns a budget refusal into the model's error for it, keeping the
// driver's error in the chain for the log.
func classify(err error) error {
	var exception *ch.Exception
	if err == nil || !errors.As(err, &exception) {
		return err
	}
	switch exception.Code {
	case codeTooManyRows, codeTooManyBytes:
		return fmt.Errorf("%w: %w", model.ErrQueryBudget, err)
	case codeTimeoutExceeded:
		return fmt.Errorf("%w: %w", model.ErrQueryTimeout, err)
	}
	return err
}
