//go:build integration

package clickhouse_test

import (
	"context"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
	chstore "github.com/helios-io/helios/internal/storage/clickhouse"
)

func TestQueries_ReleasesSeparateTwoBuilds(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	cleanupRollups(t, client, service)

	at := bucketStart()
	trace := uniqueTraceID(t)

	var spans []model.Span
	for i := 0; i < 40; i++ {
		old := serverSpanAt(service, at.Add(-time.Minute), trace, byte(i), 10_000_000, model.StatusOK)
		old.ServiceVersion = "v1"
		spans = append(spans, old)

		status := model.StatusOK
		if i%4 == 0 {
			status = model.StatusError
		}
		fresh := serverSpanAt(service, at, trace, byte(100+i), 10_000_000, status)
		fresh.ServiceVersion = "v2"
		spans = append(spans, fresh)
	}
	writeSpans(t, client, spans)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	releases, err := chstore.NewQueries(client).Releases(ctx, model.ReleaseFilter{Service: service, Range: testRange(at)})
	if err != nil {
		t.Fatalf("Releases: %v", err)
	}
	if len(releases) != 2 || releases[0].Version != "v2" || releases[1].Version != "v1" {
		t.Fatalf("releases = %+v, want v2 then v1", releases)
	}
	if releases[0].Calls != 40 || releases[0].Errors != 10 || len(releases[0].Operations) != 1 {
		t.Fatalf("v2 = %+v, want 40 calls, 10 errors, one operation", releases[0])
	}

	c := model.CompareReleases(releases[1], releases[0])
	if c.Verdict != model.ReleaseRegressed {
		t.Fatalf("verdict = %s, want regressed for 0%% → 25%%", c.Verdict)
	}
}
