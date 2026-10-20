package clickhouse

import (
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// The token is what makes a WAL retry recognisable, so it must be the same
// for the same batch however the batch was rebuilt (a map's iteration order
// included), and different for anything else.
func TestTokens_SameBatchSameToken(t *testing.T) {
	at := time.Date(2026, 10, 20, 12, 0, 0, 0, time.UTC)
	span := func(b byte) model.Span { return model.Span{TraceID: model.TraceID{b}, SpanID: model.SpanID{b}} }
	a, b := []model.Span{span(1), span(2)}, []model.Span{span(1), span(2)}
	if spanToken("spans", a) != spanToken("spans", b) {
		t.Fatal("the same spans gave two tokens")
	}
	if spanToken("spans", a) == spanToken("spans", []model.Span{span(2), span(1)}) {
		t.Error("a reordered batch is a different insert and must not share a token")
	}
	if spanToken("spans", a) == spanToken("spans_unsampled", a) {
		t.Error("the two span tables must not share tokens")
	}

	point := func(attrs map[string]string) []model.MetricPoint {
		return []model.MetricPoint{{Timestamp: at, Name: "m", ServiceName: "s", Attributes: attrs, Value: 1}}
	}
	// Built twice so the maps are two allocations with their own iteration.
	if metricToken(point(map[string]string{"a": "1", "b": "2", "c": "3"})) != metricToken(point(map[string]string{"c": "3", "b": "2", "a": "1"})) {
		t.Error("map order changed the metric token")
	}
	if metricToken(point(nil)) == metricToken([]model.MetricPoint{{Timestamp: at, Name: "m", ServiceName: "s", Value: 2}}) {
		t.Error("a different value must give a different token")
	}

	log := []model.LogRecord{{Timestamp: at, ServiceName: "s", Body: "hello"}}
	if logToken(log) != logToken([]model.LogRecord{{Timestamp: at, ServiceName: "s", Body: "hello"}}) {
		t.Error("the same log record gave two tokens")
	}
	if logToken(log) == logToken([]model.LogRecord{{Timestamp: at, ServiceName: "s", Body: "hello!"}}) {
		t.Error("a different body must give a different token")
	}
	// Field boundaries are length-prefixed: "ab"+"c" is not "a"+"bc".
	if edgeToken([]model.Edge{{ClientService: "ab", ServerService: "c"}}) == edgeToken([]model.Edge{{ClientService: "a", ServerService: "bc"}}) {
		t.Error("two different edges collided")
	}
}
