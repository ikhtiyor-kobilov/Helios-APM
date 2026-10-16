//go:build integration

package clickhouse

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/config"
	"github.com/helios-io/helios/internal/model"
)

// The sampler names a trace's entry point in Go (model.TransactionName) and
// the transaction list names it in SQL (transactionNameExpr). A diagnostic
// session started from the list is matched by the sampler, so the two must
// give the same answer for the same name — asked of ClickHouse itself, since
// only it can say what its regular expressions match.
func TestTransactionName_GoAndClickHouseAgree(t *testing.T) {
	cfg, err := config.Load(os.LookupEnv)
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client, err := Connect(ctx, cfg.ClickHouse)
	if err != nil {
		t.Fatalf("connect clickhouse: %v", err)
	}
	defer client.Close()

	for _, name := range []string{
		"GET /orders/8412",
		"GET /v2/orders",
		"GET /users/3f2504e0-4f89-11d3-9a0c-0305e82c3301/x",
		"GET /blobs/0123456789abcdef0123",
		"GET /people/ana@example.com",
		"GET /orders/2/items/7",
		"GET /a//b",
		"GET /deadbeef",
		"SELECT orders",
		"/",
		"",
	} {
		var got string
		row := client.Conn.QueryRow(ctx, fmt.Sprintf("SELECT "+transactionNameExpr, "?"), name)
		if err := row.Scan(&got); err != nil {
			t.Fatalf("%q: %v", name, err)
		}
		if want := model.TransactionName(name); got != want {
			t.Errorf("%q: ClickHouse says %q, Go says %q", name, got, want)
		}
	}
}
