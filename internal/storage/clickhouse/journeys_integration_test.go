//go:build integration

package clickhouse_test

import (
	"context"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
	chstore "github.com/helios-io/helios/internal/storage/clickhouse"
)

// A funnel walked by five shoppers, read by ClickHouse's windowFunnel: only a
// chain in step order counts, and a cart nobody can be named in is counted as
// a call but not as a user.
func TestQueries_AJourneyFunnelCountsUsersInStepOrder(t *testing.T) {
	client := connect(t)
	web := uniqueService(t)
	api := web + "_api"
	cleanup(t, client, web)
	cleanup(t, client, api)
	cleanupRollups(t, client, web)
	cleanupRollups(t, client, api)

	at := bucketStart()
	var spans []model.Span
	visit := func(user, service, name string, offset time.Duration) {
		s := serverSpanAt(service, at.Add(offset), uniqueTraceID(t), 1, 1_000_000, model.StatusOK)
		s.Name = name
		if user != "" {
			s.Attributes = map[string]string{"enduser.id": user}
		}
		spans = append(spans, s)
	}
	visit("u1", web, "GET /cart", 0)
	visit("u1", api, "POST /checkout/11", time.Second)
	visit("u1", api, "POST /pay", 2*time.Second)
	visit("u2", web, "GET /cart", 0)
	visit("u2", api, "POST /checkout/12", 3*time.Second)
	visit("u3", web, "GET /cart", time.Second)
	visit("u4", api, "POST /checkout/14", 0) // never had a cart
	visit("u5", web, "GET /cart", 0)
	visit("u5", api, "POST /pay", time.Second) // paid without the checkout step
	visit("", web, "GET /cart", 0)             // nobody can be named
	writeSpans(t, client, spans)

	journey := model.Journey{Name: "buy", WindowMinutes: 30, Steps: []model.JourneyStep{
		{Service: web, Transaction: "GET /cart"},
		{Service: api, Transaction: "POST /checkout/{id}"},
		{Service: api, Transaction: "POST /pay"},
	}}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	funnel, err := chstore.NewQueries(client).JourneyFunnel(ctx, journey, model.JourneyFilter{
		Range: testRange(at), UserAttributes: model.DefaultUserAttributes,
	})
	if err != nil {
		t.Fatalf("JourneyFunnel: %v", err)
	}
	want := []uint64{4, 2, 1}
	for i, step := range funnel.Steps {
		if step.Users != want[i] {
			t.Errorf("step %d (%s) users = %d, want %d", i+1, step.Transaction, step.Users, want[i])
		}
	}
	if funnel.Calls != 5 || funnel.Identified != 4 {
		t.Errorf("coverage = %d of %d, want 4 of 5", funnel.Identified, funnel.Calls)
	}
}
