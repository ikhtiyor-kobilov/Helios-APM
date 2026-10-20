package pipeline

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

func testSpans(n int, service string) []model.Span {
	spans := make([]model.Span, n)
	for i := range spans {
		spans[i] = model.Span{
			Timestamp:   time.Date(2026, 8, 30, 14, 22, 10, i, time.UTC),
			ServiceName: service,
			Name:        "op",
			Kind:        model.KindServer,
			DurationNS:  uint64(i) * 1000,
			StatusCode:  model.StatusOK,
			Attributes:  map[string]string{"i": string(rune('a' + i%26))},
		}
		spans[i].TraceID[0] = byte(i)
		spans[i].SpanID[0] = byte(i)
	}
	return spans
}

func openWAL(t *testing.T, dir string, maxBytes int64) *WAL[model.Span] {
	t.Helper()
	w, err := OpenWAL[model.Span](WALOptions{Dir: dir, MaxBytes: maxBytes, SegmentBytes: 4096})
	if err != nil {
		t.Fatalf("OpenWAL: %v", err)
	}
	t.Cleanup(func() { _ = w.Close() })
	return w
}

func drain(t *testing.T, w *WAL[model.Span]) []model.Span {
	t.Helper()
	var got []model.Span
	if err := w.Replay(func(batch []model.Span) error {
		got = append(got, batch...)
		return nil
	}); err != nil {
		t.Fatalf("Replay: %v", err)
	}
	return got
}

func TestWAL_AppendThenReplayRoundTrips(t *testing.T) {
	w := openWAL(t, t.TempDir(), 1<<20)
	want := testSpans(3, "checkout")

	if err := w.Append(want); err != nil {
		t.Fatalf("Append: %v", err)
	}

	got := drain(t, w)
	if len(got) != len(want) {
		t.Fatalf("replayed %d spans, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i].ServiceName != want[i].ServiceName ||
			got[i].DurationNS != want[i].DurationNS ||
			got[i].TraceID != want[i].TraceID ||
			!got[i].Timestamp.Equal(want[i].Timestamp) {
			t.Errorf("span %d round-tripped as %+v, want %+v", i, got[i], want[i])
		}
		if got[i].Attributes["i"] != want[i].Attributes["i"] {
			t.Errorf("span %d attributes = %v, want %v", i, got[i].Attributes, want[i].Attributes)
		}
	}
}

func TestWAL_ReplayPreservesBatchBoundaries(t *testing.T) {
	w := openWAL(t, t.TempDir(), 1<<20)
	if err := w.Append(testSpans(2, "a")); err != nil {
		t.Fatal(err)
	}
	if err := w.Append(testSpans(3, "b")); err != nil {
		t.Fatal(err)
	}

	var sizes []int
	if err := w.Replay(func(batch []model.Span) error {
		sizes = append(sizes, len(batch))
		return nil
	}); err != nil {
		t.Fatalf("Replay: %v", err)
	}

	if len(sizes) != 2 || sizes[0] != 2 || sizes[1] != 3 {
		t.Errorf("batch sizes = %v, want [2 3]", sizes)
	}
}

func TestWAL_RotatesSegments(t *testing.T) {
	dir := t.TempDir()
	w := openWAL(t, dir, 1<<20)

	// SegmentBytes is 4096; these batches are far larger in total.
	for i := 0; i < 12; i++ {
		if err := w.Append(testSpans(20, "checkout")); err != nil {
			t.Fatalf("Append %d: %v", i, err)
		}
	}

	segments, err := filepath.Glob(filepath.Join(dir, "*.wal"))
	if err != nil {
		t.Fatal(err)
	}
	if len(segments) < 2 {
		t.Fatalf("got %d segments, want rotation to produce more than one", len(segments))
	}

	if got := len(drain(t, w)); got != 12*20 {
		t.Errorf("replayed %d spans across segments, want %d", got, 12*20)
	}
}

func TestWAL_ReplayDeletesConsumedSegments(t *testing.T) {
	dir := t.TempDir()
	w := openWAL(t, dir, 1<<20)
	if err := w.Append(testSpans(5, "checkout")); err != nil {
		t.Fatal(err)
	}

	drain(t, w)

	segments, _ := filepath.Glob(filepath.Join(dir, "*.wal"))
	if len(segments) != 0 {
		t.Errorf("%d segments left after a successful replay, want 0", len(segments))
	}
	if w.Size() != 0 {
		t.Errorf("Size = %d after replay, want 0", w.Size())
	}
}

func TestWAL_ReplayKeepsSegmentsWhenTheHandlerFails(t *testing.T) {
	dir := t.TempDir()
	w := openWAL(t, dir, 1<<20)
	if err := w.Append(testSpans(5, "checkout")); err != nil {
		t.Fatal(err)
	}

	wantErr := errors.New("clickhouse is down")
	err := w.Replay(func([]model.Span) error { return wantErr })
	if !errors.Is(err, wantErr) {
		t.Fatalf("Replay error = %v, want %v", err, wantErr)
	}

	segments, _ := filepath.Glob(filepath.Join(dir, "*.wal"))
	if len(segments) == 0 {
		t.Error("segments were deleted even though the handler failed; those spans are lost")
	}

	// The data must still be replayable once the sink recovers.
	if got := len(drain(t, w)); got != 5 {
		t.Errorf("second replay produced %d spans, want 5", got)
	}
}

func TestWAL_SurvivesProcessRestart(t *testing.T) {
	dir := t.TempDir()

	first, err := OpenWAL[model.Span](WALOptions{Dir: dir, MaxBytes: 1 << 20, SegmentBytes: 4096})
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Append(testSpans(4, "checkout")); err != nil {
		t.Fatal(err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}

	second := openWAL(t, dir, 1<<20)
	if got := len(drain(t, second)); got != 4 {
		t.Errorf("replayed %d spans after reopening, want 4", got)
	}
}

func TestWAL_TornFinalRecordIsDroppedAndEarlierOnesSurvive(t *testing.T) {
	dir := t.TempDir()
	w := openWAL(t, dir, 1<<20)
	if err := w.Append(testSpans(2, "first")); err != nil {
		t.Fatal(err)
	}
	if err := w.Append(testSpans(2, "second")); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	// Simulate a crash mid-write by chopping the tail of the segment.
	segments, _ := filepath.Glob(filepath.Join(dir, "*.wal"))
	if len(segments) != 1 {
		t.Fatalf("expected one segment, got %d", len(segments))
	}
	info, err := os.Stat(segments[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(segments[0], info.Size()-8); err != nil {
		t.Fatal(err)
	}

	reopened := openWAL(t, dir, 1<<20)
	got := drain(t, reopened)

	if len(got) != 2 {
		t.Fatalf("replayed %d spans, want the 2 from the intact record", len(got))
	}
	if got[0].ServiceName != "first" {
		t.Errorf("surviving span is from %q, want first", got[0].ServiceName)
	}
}

func TestWAL_CorruptedRecordStopsThatSegment(t *testing.T) {
	dir := t.TempDir()
	w := openWAL(t, dir, 1<<20)
	if err := w.Append(testSpans(2, "first")); err != nil {
		t.Fatal(err)
	}
	if err := w.Append(testSpans(2, "second")); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	segments, _ := filepath.Glob(filepath.Join(dir, "*.wal"))
	data, err := os.ReadFile(segments[0])
	if err != nil {
		t.Fatal(err)
	}
	// Flip a byte inside the first record's payload.
	data[recordHeaderSize+4] ^= 0xff
	if err := os.WriteFile(segments[0], data, 0o600); err != nil {
		t.Fatal(err)
	}

	reopened := openWAL(t, dir, 1<<20)
	if got := len(drain(t, reopened)); got != 0 {
		t.Errorf("replayed %d spans past a checksum failure, want 0", got)
	}
	// And it is counted, so the loss is visible rather than silent.
	if n := reopened.Corruptions(); n != 1 {
		t.Errorf("Corruptions = %d, want 1", n)
	}
}

func TestWAL_RejectsAppendPastTheSizeLimit(t *testing.T) {
	w := openWAL(t, t.TempDir(), 2048)

	var err error
	for i := 0; i < 100 && err == nil; i++ {
		err = w.Append(testSpans(20, "checkout"))
	}

	if !errors.Is(err, ErrWALFull) {
		t.Fatalf("error = %v, want ErrWALFull once the limit is passed", err)
	}
}

func TestWAL_EmptyAppendIsANoOp(t *testing.T) {
	dir := t.TempDir()
	w := openWAL(t, dir, 1<<20)

	if err := w.Append(nil); err != nil {
		t.Fatalf("Append(nil): %v", err)
	}
	if w.Size() != 0 {
		t.Errorf("Size = %d after an empty append, want 0", w.Size())
	}
	if got := len(drain(t, w)); got != 0 {
		t.Errorf("replayed %d spans, want 0", got)
	}
}

func TestWAL_ReplayOnAnEmptyLogIsANoOp(t *testing.T) {
	w := openWAL(t, t.TempDir(), 1<<20)
	calls := 0
	if err := w.Replay(func([]model.Span) error { calls++; return nil }); err != nil {
		t.Fatalf("Replay: %v", err)
	}
	if calls != 0 {
		t.Errorf("handler called %d times on an empty log", calls)
	}
}

func TestWAL_ConcurrentAppendsAreSafe(t *testing.T) {
	dir := t.TempDir()
	w := openWAL(t, dir, 1<<20)

	const writers, perWriter = 8, 10
	var wg sync.WaitGroup
	wg.Add(writers)
	for i := 0; i < writers; i++ {
		go func() {
			defer wg.Done()
			for j := 0; j < perWriter; j++ {
				if err := w.Append(testSpans(2, "checkout")); err != nil {
					t.Errorf("Append: %v", err)
					return
				}
			}
		}()
	}
	wg.Wait()

	if got, want := len(drain(t, w)), writers*perWriter*2; got != want {
		t.Errorf("replayed %d spans, want %d", got, want)
	}
}
