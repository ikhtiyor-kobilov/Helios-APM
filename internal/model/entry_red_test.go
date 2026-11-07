package model

import (
	"context"
	"errors"
	"testing"
)

type redByKind struct {
	series map[string]REDSeries
	errs   map[string]error
	asked  []string
}

func (r *redByKind) RED(_ context.Context, f REDFilter) (REDSeries, error) {
	r.asked = append(r.asked, f.Kind)
	return r.series[f.Kind], r.errs[f.Kind]
}

func called(service string, calls uint64) REDSeries {
	return REDSeries{Service: service, Points: []REDPoint{{RED: RED{Calls: calls}}}}
}

func TestEntryREDReadsWhatAServiceWasAskedToDo(t *testing.T) {
	server, consumer := KindServer.String(), KindConsumer.String()

	t.Run("a service that serves is judged by its callers and asks nothing more", func(t *testing.T) {
		reader := &redByKind{series: map[string]REDSeries{server: called("api", 5), consumer: called("api", 900)}}
		got, err := EntryRED(context.Background(), reader, REDFilter{Service: "api", Kind: "client"})
		if err != nil || got.Points[0].Calls != 5 {
			t.Fatalf("got %+v, %v", got, err)
		}
		if len(reader.asked) != 1 {
			t.Fatalf("asked %v", reader.asked)
		}
	})

	t.Run("a queue worker is judged by what it consumed", func(t *testing.T) {
		reader := &redByKind{series: map[string]REDSeries{server: {Service: "worker"}, consumer: called("worker", 40)}}
		got, err := EntryRED(context.Background(), reader, REDFilter{Service: "worker"})
		if err != nil || got.Points[0].Calls != 40 {
			t.Fatalf("got %+v, %v", got, err)
		}
	})

	t.Run("a service doing neither is still the empty answer the server gave", func(t *testing.T) {
		reader := &redByKind{series: map[string]REDSeries{server: {Service: "idle", StepSeconds: 60}}}
		got, err := EntryRED(context.Background(), reader, REDFilter{Service: "idle"})
		if err != nil || got.StepSeconds != 60 {
			t.Fatalf("got %+v, %v", got, err)
		}
	})

	t.Run("a failure reading what it serves is reported", func(t *testing.T) {
		reader := &redByKind{errs: map[string]error{server: errors.New("down")}}
		if _, err := EntryRED(context.Background(), reader, REDFilter{}); err == nil {
			t.Fatal("the error was swallowed")
		}
	})

	t.Run("a failure reading what it consumed keeps the answer it had", func(t *testing.T) {
		reader := &redByKind{
			series: map[string]REDSeries{server: {Service: "idle"}},
			errs:   map[string]error{consumer: errors.New("down")},
		}
		got, err := EntryRED(context.Background(), reader, REDFilter{})
		if err != nil || got.Service != "idle" {
			t.Fatalf("got %+v, %v", got, err)
		}
	})
}
