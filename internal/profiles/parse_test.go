package profiles

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/google/pprof/profile"
)

// cpuProfile is what Go's net/http/pprof writes for a CPU profile: two sample
// types, samples/count and cpu/nanoseconds; handle is inlined into serve.
func cpuProfile(t *testing.T) []byte {
	t.Helper()
	main := &profile.Function{ID: 1, Name: "main.main", Filename: "/app/main.go"}
	serve := &profile.Function{ID: 2, Name: "main.serve", Filename: "/app/server.go"}
	handle := &profile.Function{ID: 3, Name: "main.handle", Filename: "/app/server.go"}
	hash := &profile.Function{ID: 4, Name: "crypto/sha256.block", Filename: "/go/src/crypto/sha256/block.go"}
	locMain := &profile.Location{ID: 1, Line: []profile.Line{{Function: main, Line: 12}}}
	// Inlined: the innermost line first, the caller it was inlined into last.
	locServe := &profile.Location{ID: 2, Line: []profile.Line{{Function: handle, Line: 40}, {Function: serve, Line: 22}}}
	locHash := &profile.Location{ID: 3, Line: []profile.Line{{Function: hash, Line: 99}}}
	p := &profile.Profile{
		SampleType: []*profile.ValueType{{Type: "samples", Unit: "count"}, {Type: "cpu", Unit: "nanoseconds"}},
		TimeNanos:  time.Date(2026, 11, 27, 6, 0, 0, 0, time.UTC).UnixNano(),
		Function:   []*profile.Function{main, serve, handle, hash},
		Location:   []*profile.Location{locMain, locServe, locHash},
		Sample: []*profile.Sample{
			{Location: []*profile.Location{locHash, locServe, locMain}, Value: []int64{30, 300_000_000}, Label: map[string][]string{"route": {"/pay"}}},
			{Location: []*profile.Location{locServe, locMain}, Value: []int64{10, 0}},
		},
	}
	var buf bytes.Buffer
	if err := p.Write(&buf); err != nil { // gzip-compressed, as served
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestParseKeepsEveryFrameRootFirstWithItsLine(t *testing.T) {
	rows, err := Parse(cpuProfile(t), Meta{Service: "checkout", Environment: "production", Version: "v2", Type: "cpu"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	// Three non-zero values: 30 samples and 300ms for the first, 10 samples for
	// the second (its zero CPU adds nothing).
	if len(rows) != 3 {
		t.Fatalf("rows = %d, want 3", len(rows))
	}
	first := rows[0]
	want := []string{
		"main.main\t/app/main.go:12",
		"main.serve\t/app/server.go:22",
		"main.handle\t/app/server.go:40",
		"crypto/sha256.block\t/go/src/crypto/sha256/block.go:99",
	}
	if strings.Join(first.Stack, " | ") != strings.Join(want, " | ") {
		t.Errorf("stack = %q\nwant %q", first.Stack, want)
	}
	if first.SampleType != "samples" || first.SampleUnit != "count" || first.Value != 30 {
		t.Errorf("first row = %+v", first)
	}
	if rows[1].SampleType != "cpu" || rows[1].Value != 300_000_000 || rows[1].Labels["route"] != "/pay" {
		t.Errorf("cpu row = %+v", rows[1])
	}
	if !first.Timestamp.Equal(time.Date(2026, 11, 27, 6, 0, 0, 0, time.UTC)) || first.Service != "checkout" ||
		first.Environment != "production" || first.Version != "v2" || first.ProfileType != "cpu" {
		t.Errorf("meta = %+v", first)
	}
}

func TestParseRefusesWhatItCannotFile(t *testing.T) {
	body := cpuProfile(t)
	for _, c := range []struct {
		meta Meta
		body []byte
		want string
	}{
		{Meta{Type: "cpu"}, body, "service is required"},
		{Meta{Service: "checkout", Type: "flame"}, body, `type "flame"`},
		{Meta{Service: "checkout", Type: "cpu"}, []byte("not a profile"), "not a pprof profile"},
	} {
		if _, err := Parse(c.body, c.meta, time.Now()); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("Parse(%+v) error = %v, want %q", c.meta, err, c.want)
		}
	}
}

func TestAFrameWithoutAFileIsItsName(t *testing.T) {
	if got := Frame(profile.Line{Function: &profile.Function{Name: "runtime.goexit"}}); got != "runtime.goexit" {
		t.Errorf("frame = %q", got)
	}
	if got := Frame(profile.Line{}); got != "?" {
		t.Errorf("frame = %q", got)
	}
}
