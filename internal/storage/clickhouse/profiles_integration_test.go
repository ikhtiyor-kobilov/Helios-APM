//go:build integration

package clickhouse_test

import (
	"context"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
	chstore "github.com/helios-io/helios/internal/storage/clickhouse"
)

// Two CPU samples and one heap sample: the top picks CPU time unasked, ranks
// the leaf by its own time, counts a recursive frame once, and names the line.
func TestQueries_ProfileTopRanksFunctionsAndLines(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		_ = client.Conn.Exec(ctx, "ALTER TABLE "+client.Database+".profiles DELETE WHERE service_name = ?", service)
	})

	at := bucketStart()
	row := func(profileType, sampleType, unit string, value int64, stack ...string) model.ProfileSample {
		return model.ProfileSample{Timestamp: at, Service: service, Environment: "itest", ProfileType: profileType,
			SampleType: sampleType, SampleUnit: unit, Stack: stack, Value: value}
	}
	rows := []model.ProfileSample{
		row("cpu", "samples", "count", 30, "main.main\tmain.go:12", "main.walk\ttree.go:8", "main.walk\ttree.go:8", "main.hash\thash.go:99"),
		row("cpu", "cpu", "nanoseconds", 300, "main.main\tmain.go:12", "main.walk\ttree.go:8", "main.walk\ttree.go:8", "main.hash\thash.go:99"),
		row("cpu", "cpu", "nanoseconds", 100, "main.main\tmain.go:12", "main.walk\ttree.go:11"),
		row("heap", "inuse_space", "bytes", 4096, "main.main\tmain.go:12", "main.cache\tcache.go:3"),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := chstore.NewProfileWriter(client).WriteProfiles(ctx, rows); err != nil {
		t.Fatalf("WriteProfiles: %v", err)
	}

	top, err := chstore.NewQueries(client).ProfileTop(ctx, model.ProfileFilter{
		Range: model.TimeRange{From: at.Add(-time.Minute), To: at.Add(time.Minute)}, Service: service,
	})
	if err != nil {
		t.Fatalf("ProfileTop: %v", err)
	}
	if len(top.Kinds) != 3 || top.ProfileType != "cpu" || top.SampleType != "cpu" || top.Unit != "nanoseconds" || top.Total != 400 {
		t.Fatalf("top = %+v, want CPU time (400ns) picked from three kinds", top)
	}
	want := map[string][2]int64{"main.hash": {300, 300}, "main.walk": {100, 400}, "main.main": {0, 400}}
	if len(top.Functions) != 3 {
		t.Fatalf("functions = %+v", top.Functions)
	}
	for _, fn := range top.Functions {
		if w := want[fn.Function]; fn.Self != w[0] || fn.Total != w[1] {
			t.Errorf("%s self/total = %d/%d, want %d/%d (recursion counted once)", fn.Function, fn.Self, fn.Total, w[0], w[1])
		}
	}
	if top.Functions[0].Function != "main.hash" {
		t.Errorf("first = %s, want the leaf with the most own time", top.Functions[0].Function)
	}
	if len(top.Lines) != 2 || top.Lines[0].Location != "hash.go:99" || top.Lines[1].Location != "tree.go:11" {
		t.Errorf("lines = %+v, want hash.go:99 then tree.go:11", top.Lines)
	}

	heap, err := chstore.NewQueries(client).ProfileTop(ctx, model.ProfileFilter{
		Range: model.TimeRange{From: at.Add(-time.Minute), To: at.Add(time.Minute)}, Service: service, ProfileType: "heap",
	})
	if err != nil || heap.SampleType != "inuse_space" || heap.Total != 4096 {
		t.Fatalf("heap = %+v, %v", heap, err)
	}
}
