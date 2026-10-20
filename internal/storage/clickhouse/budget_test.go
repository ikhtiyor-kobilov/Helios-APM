package clickhouse

import (
	"errors"
	"fmt"
	"testing"

	ch "github.com/ClickHouse/clickhouse-go/v2"

	"github.com/helios-io/helios/internal/model"
)

func TestClassify_BudgetAndTimeoutAreTheirOwnErrors(t *testing.T) {
	wrap := func(code int32) error {
		return fmt.Errorf("query spans: %w", &ch.Exception{Code: code, Message: "limit"})
	}
	if err := classify(wrap(codeTooManyRows)); !errors.Is(err, model.ErrQueryBudget) {
		t.Errorf("TOO_MANY_ROWS = %v, want ErrQueryBudget", err)
	}
	if err := classify(wrap(codeTooManyBytes)); !errors.Is(err, model.ErrQueryBudget) {
		t.Errorf("TOO_MANY_BYTES = %v, want ErrQueryBudget", err)
	}
	if err := classify(wrap(codeTimeoutExceeded)); !errors.Is(err, model.ErrQueryTimeout) {
		t.Errorf("TIMEOUT_EXCEEDED = %v, want ErrQueryTimeout", err)
	}
	// The driver's error stays in the chain, for the log.
	var exception *ch.Exception
	if !errors.As(classify(wrap(codeTooManyRows)), &exception) {
		t.Error("the exception must survive the classification")
	}
	// Anything else is left alone.
	other := wrap(60) // UNKNOWN_TABLE
	if err := classify(other); err != other {
		t.Errorf("an unrelated exception was rewrapped: %v", err)
	}
	if classify(nil) != nil {
		t.Error("nil must stay nil")
	}
}

func TestWithReadBudget_ZeroIsUnbounded(t *testing.T) {
	q := NewQueries(&Client{Database: "helios"})
	if q.WithReadBudget(0) != q {
		t.Fatal("a zero budget must return the queries unchanged")
	}
	if _, ok := q.WithReadBudget(10).client.Conn.(budgetConn); !ok {
		t.Fatal("a budget must wrap the connection")
	}
}
