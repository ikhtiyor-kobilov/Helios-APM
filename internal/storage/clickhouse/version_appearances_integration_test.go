//go:build integration

package clickhouse_test

import (
	"context"
	"encoding/hex"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
	chstore "github.com/helios-io/helios/internal/storage/clickhouse"
)

func appearancesOf(t *testing.T, client *chstore.Client, service string, window model.TimeRange) []model.VersionAppearance {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	all, err := chstore.NewQueries(client).VersionAppearances(ctx, window)
	if err != nil {
		t.Fatalf("VersionAppearances: %v", err)
	}
	var mine []model.VersionAppearance
	for _, a := range all {
		if a.Service == service {
			mine = append(mine, a)
		}
	}
	return mine
}

// A rollout nobody posted: v1 serves, then v2's first span. The deploy is
// v2, at that span, replacing v1, and v1 is not one: nothing served before
// it to compare with.
func TestQueries_VersionAppearancesFindTheBuildThatReplacedAnother(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	cleanupRollups(t, client, service)

	at := bucketStart()
	oldTrace, newTrace := uniqueTraceID(t), uniqueTraceID(t)

	var spans []model.Span
	for minute := 10; minute >= 1; minute-- {
		old := serverSpanAt(service, at.Add(-time.Duration(minute)*time.Minute), oldTrace, byte(minute), 5_000_000, model.StatusOK)
		old.ServiceVersion = "v1"
		spans = append(spans, old)
	}
	firstNew := at.Add(17 * time.Second)
	for i := 0; i < 3; i++ {
		fresh := serverSpanAt(service, firstNew.Add(time.Duration(i)*10*time.Second), newTrace, byte(100+i), 5_000_000, model.StatusOK)
		fresh.ServiceVersion = "v2"
		if i > 0 {
			fresh.TraceID = uniqueTraceID(t)
		}
		spans = append(spans, fresh)
	}
	writeSpans(t, client, spans)

	got := appearancesOf(t, client, service, model.TimeRange{From: at.Add(-30 * time.Minute), To: at.Add(5 * time.Minute)})
	if len(got) != 1 {
		t.Fatalf("appearances = %+v, want only v2", got)
	}
	a := got[0]
	if a.Version != "v2" || a.PreviousVersion != "v1" || a.Environment != "itest" {
		t.Errorf("appearance = %+v, want v2 replacing v1 in itest", a)
	}
	if !a.FirstSeen.Equal(firstNew) {
		t.Errorf("first seen = %s, want the first span %s", a.FirstSeen, firstNew)
	}
	if a.FirstTraceID != hex.EncodeToString(newTrace[:]) {
		t.Errorf("first trace = %s, want %x", a.FirstTraceID, newTrace[:])
	}
}

// Two releases inside one hour: the build v3 replaced is the one serving when
// it came, not the busier one before that. 2026-12-23: 1.0.2 shipped 16
// minutes after 1.0.1 and was recorded as 1.0.0 → 1.0.2.
func TestQueries_VersionAppearancesNameTheLastBuildNotTheBusiest(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	cleanupRollups(t, client, service)

	at := bucketStart()
	trace := uniqueTraceID(t)

	var spans []model.Span
	serve := func(version string, from, to int) {
		for minute := from; minute >= to; minute-- {
			s := serverSpanAt(service, at.Add(-time.Duration(minute)*time.Minute), trace, byte(minute), 5_000_000, model.StatusOK)
			s.ServiceVersion = version
			spans = append(spans, s)
		}
	}
	serve("v1", 40, 15)
	serve("v2", 12, 5)
	serve("v3", 0, 0)
	writeSpans(t, client, spans)

	got := appearancesOf(t, client, service, model.TimeRange{From: at.Add(-50 * time.Minute), To: at.Add(5 * time.Minute)})
	if len(got) != 2 || got[0].Version != "v2" || got[0].PreviousVersion != "v1" ||
		got[1].Version != "v3" || got[1].PreviousVersion != "v2" {
		t.Fatalf("appearances = %+v, want v2 replacing v1, then v3 replacing v2", got)
	}
}

// A build that served in the hour before is not new when it shows up again:
// a restarted pod, or one replica of a mixed fleet coming back.
func TestQueries_VersionAppearancesSkipABuildThatServedInTheHourBefore(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	cleanupRollups(t, client, service)

	at := bucketStart()
	trace := uniqueTraceID(t)

	var spans []model.Span
	for _, minute := range []int{40, 39, 38} {
		s := serverSpanAt(service, at.Add(-time.Duration(minute)*time.Minute), trace, byte(minute), 5_000_000, model.StatusOK)
		s.ServiceVersion = "v1"
		spans = append(spans, s)
	}
	for _, minute := range []int{30, 20} {
		s := serverSpanAt(service, at.Add(-time.Duration(minute)*time.Minute), trace, byte(minute), 5_000_000, model.StatusOK)
		s.ServiceVersion = "v0"
		spans = append(spans, s)
	}
	back := serverSpanAt(service, at, trace, 1, 5_000_000, model.StatusOK)
	back.ServiceVersion = "v1"
	spans = append(spans, back)
	writeSpans(t, client, spans)

	// The window opens after v1's first run, so v1 comes back as a
	// candidate; v0 replaced v1 and is found, v1's return is not.
	got := appearancesOf(t, client, service, model.TimeRange{From: at.Add(-35 * time.Minute), To: at.Add(5 * time.Minute)})
	if len(got) != 1 || got[0].Version != "v0" || got[0].PreviousVersion != "v1" {
		t.Fatalf("appearances = %+v, want only v0 replacing v1", got)
	}
}
