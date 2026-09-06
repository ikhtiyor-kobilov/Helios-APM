package clickhouse

import (
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

func TestBuildHeatmapQuery_BucketsTimeAndLatency(t *testing.T) {
	sql, args := buildHeatmapQuery("`helios`", model.HeatmapFilter{
		Range:     testRange(),
		Service:   "checkout",
		Operation: "GET /cart",
		Step:      time.Minute,
		Exemplars: 3,
	})

	if !strings.Contains(sql, "GROUP BY ts, bucket") {
		t.Errorf("cells are not a time-by-latency grid:\n%s", sql)
	}
	// The bucket expression must be the SQL twin of analysis.BucketOf.
	if !strings.Contains(sql, "log10(greatest(duration_ns, 1)) * 2") {
		t.Errorf("latency bands are not logarithmic:\n%s", sql)
	}
	// The step is bound, as in the RED query: the interval unit is syntax and
	// cannot be a parameter, but the divisor can.
	if got := args[0]; got != int64(60) {
		t.Errorf("first arg = %v, want the step in seconds", got)
	}
	if !containsArg(args, "GET /cart") {
		t.Errorf("args %v do not carry the operation", args)
	}
}

// Errors are sampled separately and merged first: a cell holding one failure
// among two hundred slow requests is about that failure, and a uniform sample
// of the cell would almost never show it.
func TestBuildHeatmapQuery_SamplesErrorsSeparately(t *testing.T) {
	sql, _ := buildHeatmapQuery("`helios`", model.HeatmapFilter{
		Range: testRange(), Service: "checkout", Exemplars: 4,
	})
	if !strings.Contains(sql, "groupArraySampleIf(4)") {
		t.Errorf("no error-only exemplar sample:\n%s", sql)
	}
	if !strings.Contains(sql, "groupArraySample(4)") {
		t.Errorf("no general exemplar sample:\n%s", sql)
	}
}

func TestBuildHeatmapQuery_AppliesScopeAndErrorNarrowing(t *testing.T) {
	sql, args := buildHeatmapQuery("`helios`", model.HeatmapFilter{
		Range:           testRange(),
		OnlyErrors:      true,
		AllowedServices: []string{"checkout"},
	})
	if !strings.Contains(sql, "status_code = 'error'") {
		t.Errorf("OnlyErrors did not narrow:\n%s", sql)
	}
	if !strings.Contains(sql, "service_name IN") || !containsArg(args, "checkout") {
		t.Errorf("scope not applied:\n%s", sql)
	}
}

func TestParseExemplar(t *testing.T) {
	got, ok := parseExemplar("0123456789ABCDEF0123456789ABCDEF:1500000:1")
	if !ok {
		t.Fatal("a well-formed exemplar was rejected")
	}
	if got.TraceID != "0123456789abcdef0123456789abcdef" {
		t.Errorf("trace id = %q, want it lowercased like every other id in the API", got.TraceID)
	}
	if got.DurationNS != 1_500_000 || !got.Error {
		t.Errorf("exemplar = %+v", got)
	}

	for _, bad := range []string{"", "abc", "abc:notanumber:0", "abc:1:2:3"} {
		if _, ok := parseExemplar(bad); ok {
			t.Errorf("%q was accepted", bad)
		}
	}
}

// The merge is what makes an error exemplar reachable: errors first, then as
// many others as the cell is allowed, and never more than the caller asked
// for.
func TestMergeExemplars(t *testing.T) {
	errors := []string{"aa:10:1", "bb:20:1"}
	others := []string{"cc:30:0", "aa:10:1", "dd:40:0"}

	got := mergeExemplars(errors, others, 3)
	if len(got) != 3 {
		t.Fatalf("exemplars = %d, want 3", len(got))
	}
	if !got[0].Error || !got[1].Error {
		t.Errorf("errors did not come first: %+v", got)
	}
	if got[2].TraceID != "cc" {
		t.Errorf("third exemplar = %+v, want the first non-error", got[2])
	}

	for i := range got {
		for j := i + 1; j < len(got); j++ {
			if got[i].TraceID == got[j].TraceID {
				t.Errorf("duplicate exemplar %s", got[i].TraceID)
			}
		}
	}
}

func TestBuildAttributeCountsQuery_ScansHoistedColumnsAndBothMaps(t *testing.T) {
	sql, args := buildAttributeCountsQuery("`helios`", model.SpanPopulation{
		Range:         testRange(),
		Service:       "checkout",
		MinDurationNS: 2_000_000_000,
	}, nil, 400)

	for _, want := range []string{"http.route", "span_attrs", "resource_attrs", "arrayJoin"} {
		if !strings.Contains(sql, want) {
			t.Errorf("missing %q in:\n%s", want, sql)
		}
	}
	if !strings.Contains(sql, "duration_ns >= ?") {
		t.Errorf("the duration band was not applied:\n%s", sql)
	}
	if !containsArg(args, int64(2_000_000_000)) {
		t.Errorf("args %v do not carry the duration floor", args)
	}
	// An empty value explains nothing and every hoisted column has one on
	// most spans.
	if !strings.Contains(sql, "value != ''") {
		t.Errorf("empty attribute values are not excluded:\n%s", sql)
	}
}

func TestBuildAttributeCountsQuery_BandIsHalfOpenOnBothSides(t *testing.T) {
	sql, _ := buildAttributeCountsQuery("`helios`", model.SpanPopulation{
		Range:         testRange(),
		MaxDurationNS: 200_000_000,
	}, nil, 100)
	if !strings.Contains(sql, "duration_ns < ?") {
		t.Errorf("the fast population has no ceiling:\n%s", sql)
	}
	if strings.Contains(sql, "duration_ns >= ?") {
		t.Errorf("a zero floor filtered anyway:\n%s", sql)
	}
}
