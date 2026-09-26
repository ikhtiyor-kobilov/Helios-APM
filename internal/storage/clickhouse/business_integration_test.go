//go:build integration

package clickhouse_test

import (
	"context"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
	chstore "github.com/helios-io/helios/internal/storage/clickhouse"
)

func TestQueries_BusinessCountsCustomersAndMoney(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	cleanupRollups(t, client, service)

	at := bucketStart()
	order := func(i int, user, amount string, status model.StatusCode) model.Span {
		s := serverSpanAt(service, at.Add(time.Duration(i)*time.Second), uniqueTraceID(t), byte(i), 20_000_000, status)
		s.Name = "POST /checkout"
		s.Attributes = map[string]string{"enduser.id": user, "order.amount": amount, "business.currency": "USD"}
		return s
	}
	spans := []model.Span{
		order(1, "alice", "100", model.StatusOK),
		order(2, "bob", "40.5", model.StatusError),
		order(3, "bob", "40.5", model.StatusError),
		order(4, "carol", "10", model.StatusOK),
	}
	plain := serverSpanAt(service, at, uniqueTraceID(t), 9, 1_000_000, model.StatusOK)
	plain.Name = "GET /health"
	writeSpans(t, client, append(spans, plain))

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	report, err := chstore.NewQueries(client).Business(ctx, model.BusinessFilter{
		Service: service, Range: testRange(at),
		ValueAttributes: model.DefaultValueAttributes, UserAttributes: model.DefaultUserAttributes,
	})
	if err != nil {
		t.Fatalf("Business: %v", err)
	}
	tot := report.Total
	if tot.Calls != 5 || tot.Failed != 2 || tot.Users != 3 || tot.UsersFailed != 1 {
		t.Fatalf("total = %+v", tot)
	}
	if tot.ValueOK != 110 || tot.ValueFailed != 81 || tot.Currency != "USD" {
		t.Fatalf("money = %+v", tot)
	}
	if len(report.Operations) != 1 || report.Operations[0].Name != "POST /checkout" {
		t.Fatalf("operations = %+v, want only the one that carried a customer", report.Operations)
	}
}
