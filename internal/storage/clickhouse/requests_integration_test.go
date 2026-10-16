//go:build integration

package clickhouse_test

import (
	"context"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
	chstore "github.com/helios-io/helios/internal/storage/clickhouse"
)

// A span an error rule cleared is stored with an unset status and the rule's
// mark; the request grading reads its HTTP code too, and must take the mark
// over the code — and must not call its expected exception suspicious.
func TestQueries_ARequestAnErrorRuleClearedIsNotAFailure(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	cleanup(t, client, service)
	cleanupRollups(t, client, service)

	at := bucketStart()
	failed := serverSpanAt(service, at, uniqueTraceID(t), 1, 10_000_000, model.StatusUnset)
	failed.HTTPStatusCode = 503

	cleared := serverSpanAt(service, at.Add(time.Second), uniqueTraceID(t), 1, 10_000_000, model.StatusUnset)
	cleared.HTTPStatusCode = 503
	cleared.Attributes = map[string]string{model.ErrorRuleAttribute: "1"}
	cleared.Events = []model.Event{{Timestamp: cleared.Timestamp, Name: "exception",
		Attributes: map[string]string{"exception.type": "UpstreamBusy"}}}
	writeSpans(t, client, []model.Span{failed, cleared})

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	summary, err := chstore.NewQueries(client).RequestSummary(ctx, model.RequestFilter{
		Range: testRange(at), Services: []string{service},
	})
	if err != nil {
		t.Fatalf("RequestSummary: %v", err)
	}
	got := summary.Totals
	if got.Calls != 2 || got.Errors != 1 || got.Suspicious != 0 {
		t.Fatalf("calls %d, errors %d, suspicious %d; want 2, 1, 0", got.Calls, got.Errors, got.Suspicious)
	}
}
