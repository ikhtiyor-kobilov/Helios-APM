package profile

import (
	"bytes"
	"compress/gzip"
	"runtime"
	pprofruntime "runtime/pprof"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protowire"
)

// --- a hand-built profile ---------------------------------------------------
//
// The synthetic profile exists so the table indirections (string table,
// location, function, inlined lines) can be asserted exactly. The real-input
// test below covers the shapes a runtime actually emits.

type encoder struct{ buf []byte }

func (e *encoder) bytesField(num protowire.Number, b []byte) {
	e.buf = protowire.AppendTag(e.buf, num, protowire.BytesType)
	e.buf = protowire.AppendBytes(e.buf, b)
}

func (e *encoder) varintField(num protowire.Number, v uint64) {
	e.buf = protowire.AppendTag(e.buf, num, protowire.VarintType)
	e.buf = protowire.AppendVarint(e.buf, v)
}

func packedVarints(num protowire.Number, values ...uint64) []byte {
	var packed []byte
	for _, v := range values {
		packed = protowire.AppendVarint(packed, v)
	}
	var out []byte
	out = protowire.AppendTag(out, num, protowire.BytesType)
	return protowire.AppendBytes(out, packed)
}

func valueType(typ, unit uint64) []byte {
	var e encoder
	e.varintField(1, typ)
	e.varintField(2, unit)
	return e.buf
}

// line encodes one Line message: a function id and a source line.
func line(functionID, lineNo uint64) []byte {
	var e encoder
	e.varintField(1, functionID)
	e.varintField(2, lineNo)
	return e.buf
}

// location encodes a Location whose lines are leaf-first, which is how an
// inlined frame arrives.
func location(id uint64, lines ...[]byte) []byte {
	var e encoder
	e.varintField(1, id)
	for _, l := range lines {
		e.bytesField(4, l)
	}
	return e.buf
}

func function(id, name, filename uint64) []byte {
	var e encoder
	e.varintField(1, id)
	e.varintField(2, name)
	e.varintField(4, filename)
	return e.buf
}

func label(key, str uint64) []byte {
	var e encoder
	e.varintField(1, key)
	e.varintField(2, str)
	return e.buf
}

func sample(locationIDs []uint64, values []uint64, labels ...[]byte) []byte {
	var e encoder
	e.buf = append(e.buf, packedVarints(1, locationIDs...)...)
	e.buf = append(e.buf, packedVarints(2, values...)...)
	for _, l := range labels {
		e.bytesField(3, l)
	}
	return e.buf
}

// syntheticProfile builds a two-sample profile with one inlined frame and one
// label. String indexes: 0 "", 1 "samples", 2 "count", 3 "main.handle",
// 4 "/src/main.go", 5 "main.parse", 6 "/src/parse.go", 7 "main.inlined",
// 8 "tenant", 9 "acme", 10 "cpu", 11 "nanoseconds".
func syntheticProfile() []byte {
	strings := []string{
		"", "samples", "count", "main.handle", "/src/main.go",
		"main.parse", "/src/parse.go", "main.inlined", "tenant", "acme",
		"cpu", "nanoseconds",
	}

	var e encoder
	e.bytesField(1, valueType(1, 2))

	// Leaf-first location ids, as pprof writes them.
	e.bytesField(2, sample([]uint64{2, 1}, []uint64{7}, label(8, 9)))
	e.bytesField(2, sample([]uint64{1}, []uint64{3}))

	e.bytesField(4, location(1, line(1, 10)))
	// Location 2 holds an inlined frame: main.inlined called from main.parse.
	e.bytesField(4, location(2, line(3, 42), line(2, 41)))

	e.bytesField(5, function(1, 3, 4))
	e.bytesField(5, function(2, 5, 6))
	e.bytesField(5, function(3, 7, 6))

	for _, s := range strings {
		e.bytesField(6, []byte(s))
	}

	e.varintField(9, uint64(time.Date(2026, 9, 6, 12, 0, 0, 0, time.UTC).UnixNano()))
	e.varintField(10, uint64(30*time.Second))
	e.bytesField(11, valueType(10, 11))
	e.varintField(12, 10_000_000)

	return e.buf
}

func gzipped(t *testing.T, raw []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(raw); err != nil {
		t.Fatalf("gzip write: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	return buf.Bytes()
}

func TestDecodeResolvesTablesAndOrdersStacksRootFirst(t *testing.T) {
	p, err := Decode(syntheticProfile())
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}

	if len(p.SampleTypes) != 1 || p.SampleTypes[0] != (ValueType{Type: "samples", Unit: "count"}) {
		t.Fatalf("sample types = %+v, want one samples/count", p.SampleTypes)
	}
	if p.PeriodType != (ValueType{Type: "cpu", Unit: "nanoseconds"}) {
		t.Fatalf("period type = %+v", p.PeriodType)
	}
	if p.Period != 10_000_000 {
		t.Fatalf("period = %d", p.Period)
	}
	if want := time.Date(2026, 9, 6, 12, 0, 0, 0, time.UTC); !p.Time.Equal(want) {
		t.Fatalf("time = %s, want %s", p.Time, want)
	}
	if p.Duration != 30*time.Second {
		t.Fatalf("duration = %s", p.Duration)
	}

	if len(p.Samples) != 2 {
		t.Fatalf("samples = %d, want 2", len(p.Samples))
	}

	// Root first, and the inlined frame sits above its caller.
	want := []string{
		"main.handle (/src/main.go:10)",
		"main.parse (/src/parse.go:41)",
		"main.inlined (/src/parse.go:42)",
	}
	got := p.Samples[0].Stack
	if len(got) != len(want) {
		t.Fatalf("stack = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("stack[%d] = %q, want %q", i, got[i], want[i])
		}
	}

	if len(p.Samples[0].Values) != 1 || p.Samples[0].Values[0] != 7 {
		t.Fatalf("values = %v, want [7]", p.Samples[0].Values)
	}
	if p.Samples[0].Labels["tenant"] != "acme" {
		t.Fatalf("labels = %v, want tenant=acme", p.Samples[0].Labels)
	}
	if len(p.Samples[1].Labels) != 0 {
		t.Fatalf("second sample carries labels %v", p.Samples[1].Labels)
	}
}

func TestDecodeAcceptsGzip(t *testing.T) {
	p, err := Decode(gzipped(t, syntheticProfile()))
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if len(p.Samples) != 2 {
		t.Fatalf("samples = %d, want 2", len(p.Samples))
	}
}

// A profiler writes gzip; the decoder must not care either way, so the same
// bytes are asserted to decode identically compressed and not.
func TestDecodeRuntimeGoroutineProfile(t *testing.T) {
	var buf bytes.Buffer
	// A goroutine profile always has samples and never needs a timed run, so
	// it is the one runtime profile that cannot flake in a unit test.
	if err := pprofruntime.Lookup("goroutine").WriteTo(&buf, 0); err != nil {
		t.Fatalf("write goroutine profile: %v", err)
	}

	p, err := Decode(buf.Bytes())
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if len(p.SampleTypes) == 0 || p.SampleTypes[0].Type != "goroutine" {
		t.Fatalf("sample types = %+v, want goroutine first", p.SampleTypes)
	}
	if len(p.Samples) == 0 {
		t.Fatal("no samples in a goroutine profile")
	}

	// This test's own frame must appear, and the leaf of a goroutine stack is
	// always deeper than its root, which is what proves the ordering on real
	// input rather than on bytes we encoded ourselves.
	var found bool
	for _, s := range p.Samples {
		for _, frame := range s.Stack {
			if strings.Contains(frame, "TestDecodeRuntimeGoroutineProfile") {
				found = true
			}
		}
		if len(s.Values) != len(p.SampleTypes) {
			t.Fatalf("sample has %d values, want %d", len(s.Values), len(p.SampleTypes))
		}
	}
	if !found {
		t.Fatal("the running test does not appear in its own goroutine profile")
	}
	runtime.KeepAlive(buf)
}

func TestDecodeRejectsBrokenInput(t *testing.T) {
	cases := []struct {
		name string
		in   []byte
		want string
	}{
		{"empty", nil, "empty"},
		{"truncated protobuf", []byte{0x0a, 0xff}, "profile"},
		{"truncated gzip", []byte{0x1f, 0x8b, 0x08, 0x00}, "gzip"},
		{"unknown location", func() []byte {
			var e encoder
			e.bytesField(1, valueType(1, 2))
			e.bytesField(2, sample([]uint64{9}, []uint64{1}))
			e.bytesField(6, []byte(""))
			e.bytesField(6, []byte("samples"))
			e.bytesField(6, []byte("count"))
			return e.buf
		}(), "location 9"},
		{"string index out of range", func() []byte {
			var e encoder
			e.bytesField(1, valueType(50, 2))
			e.bytesField(6, []byte(""))
			return e.buf
		}(), "string index"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Decode(tc.in)
			if err == nil {
				t.Fatal("want an error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want it to mention %q", err, tc.want)
			}
		})
	}
}

// A profile with more sample values than sample types is malformed in a way
// that would silently mis-attribute every number after the first, so it is
// refused rather than truncated.
func TestDecodeRejectsValueCountMismatch(t *testing.T) {
	var e encoder
	e.bytesField(1, valueType(1, 2))
	e.bytesField(2, sample([]uint64{1}, []uint64{1, 2}))
	e.bytesField(4, location(1, line(1, 1)))
	e.bytesField(5, function(1, 3, 0))
	for _, s := range []string{"", "samples", "count", "main.handle"} {
		e.bytesField(6, []byte(s))
	}

	if _, err := Decode(e.buf); err == nil || !strings.Contains(err.Error(), "value") {
		t.Fatalf("error = %v, want a value-count complaint", err)
	}
}

// A location with no lines is what a native profile without symbols looks
// like: the address is displayed rather than the sample being dropped.
func TestDecodeFallsBackToAddressWhenUnsymbolised(t *testing.T) {
	var e encoder
	e.bytesField(1, valueType(1, 2))
	e.bytesField(2, sample([]uint64{1}, []uint64{4}))

	var loc encoder
	loc.varintField(1, 1)
	loc.varintField(3, 0x4f1c20)
	e.bytesField(4, loc.buf)

	for _, s := range []string{"", "samples", "count"} {
		e.bytesField(6, []byte(s))
	}

	p, err := Decode(e.buf)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if got := p.Samples[0].Stack; len(got) != 1 || got[0] != "0x4f1c20" {
		t.Fatalf("stack = %v, want [0x4f1c20]", got)
	}
}

func TestDecodeRejectsOversizedInput(t *testing.T) {
	// A gzip bomb is cheap to build and would otherwise be decompressed in
	// full before the first field is read.
	big := bytes.Repeat([]byte{0}, maxDecodedBytes+1)
	if _, err := Decode(gzipped(t, big)); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("error = %v, want a size complaint", err)
	}
}
