package slo

import (
	"context"
	"testing"
	"time"
)

type oneByOne struct{ calls int }

func (o *oneByOne) SLIWindow(_ context.Context, _ Objective, from, to time.Time) (Counts, error) {
	o.calls++
	return Counts{Total: uint64(to.Sub(from) / time.Minute)}, nil
}

type batched struct {
	oneByOne
	batches int
}

func (b *batched) SLIWindows(_ context.Context, _ Objective, _ time.Time, windows []time.Duration) (map[time.Duration]Counts, error) {
	b.batches++
	out := map[time.Duration]Counts{}
	for _, w := range windows {
		out[w] = Counts{Total: uint64(w / time.Minute)}
	}
	return out, nil
}

func TestReadWindows_AsksOnceWhereTheReaderCan(t *testing.T) {
	now := time.Now()
	windows := []time.Duration{time.Hour, 5 * time.Minute, time.Hour}

	b := &batched{}
	got, err := ReadWindows(context.Background(), b, Objective{}, now, windows)
	if err != nil || b.batches != 1 || b.calls != 0 {
		t.Fatalf("batched reader: %d batches, %d single calls, err %v", b.batches, b.calls, err)
	}
	if got[time.Hour].Total != 60 {
		t.Errorf("hour = %+v", got[time.Hour])
	}

	o := &oneByOne{}
	got, err = ReadWindows(context.Background(), o, Objective{}, now, windows)
	if err != nil || o.calls != 2 {
		t.Fatalf("plain reader: %d calls (a repeated window is read once), err %v", o.calls, err)
	}
	if got[5*time.Minute].Total != 5 {
		t.Errorf("5m = %+v", got[5*time.Minute])
	}
}
