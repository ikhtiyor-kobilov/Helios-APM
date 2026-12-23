//go:build integration

package clickhouse_test

import (
	"context"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
	chstore "github.com/helios-io/helios/internal/storage/clickhouse"
)

// An errors row says where it happened: the URL called (no query string),
// the hosts it ran on, the transaction its trace was, and how its count is
// spread over the window.
func TestQueries_AnErrorRowSaysWhereAndWhenItHappened(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	cleanup(t, client, service)

	at := bucketStart()
	trace := uniqueTraceID(t)
	root := serverSpanAt(service, at, trace, 1, 9_000_000, model.StatusError)
	root.Name = "POST /checkout/8412"
	root.HTTPStatusCode = 502
	root.ResourceAttributes = map[string]string{"host.name": "web-1"}

	call := serverSpanAt(service, at.Add(time.Millisecond), trace, 2, 5_000_000, model.StatusError)
	call.ParentSpanID = root.SpanID
	call.Kind = model.KindClient
	call.Name = "POST"
	call.HTTPRoute = ""
	call.HTTPStatusCode = 503
	call.HTTPURL = "http://payments:7000/charge?token=secret#frag"
	call.ResourceAttributes = map[string]string{"host.name": "web-2"}
	call.ServiceVersion = "1.4.2"
	writeSpans(t, client, []model.Span{root, call})

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	window := testRange(at)
	classes, err := chstore.NewQueries(client).Errors(ctx, model.ErrorFilter{Range: window, Service: service})
	if err != nil {
		t.Fatalf("Errors: %v", err)
	}
	var client503 *model.ErrorClass
	for i := range classes {
		if classes[i].Kind == "client" {
			client503 = &classes[i]
		}
	}
	if client503 == nil {
		t.Fatalf("classes = %+v, want the client call's row", classes)
	}
	if client503.URL != "http://payments:7000/charge" {
		t.Errorf("URL = %q, want the called URL without query or fragment", client503.URL)
	}
	if client503.ServiceVersion != "1.4.2" {
		t.Errorf("ServiceVersion = %q, want the release that failed", client503.ServiceVersion)
	}
	if len(client503.Hosts) != 1 || client503.Hosts[0] != "web-2" {
		t.Errorf("Hosts = %v, want [web-2]", client503.Hosts)
	}
	if client503.Transaction == nil || client503.Transaction.Name != "POST /checkout/{id}" || client503.Transaction.Service != service {
		t.Errorf("Transaction = %+v, want the root's normalized name", client503.Transaction)
	}
	if client503.Transaction != nil && client503.Transaction.Path != "/probe" {
		t.Errorf("Transaction.Path = %q, want the root's route", client503.Transaction.Path)
	}
	if len(client503.Trend) != model.TrendBuckets {
		t.Fatalf("Trend = %v, want %d buckets", client503.Trend, model.TrendBuckets)
	}
	var sum uint64
	for _, n := range client503.Trend {
		sum += n
	}
	if sum != client503.Occurrences {
		t.Errorf("Trend sums to %d, want the row's %d occurrences", sum, client503.Occurrences)
	}
}
