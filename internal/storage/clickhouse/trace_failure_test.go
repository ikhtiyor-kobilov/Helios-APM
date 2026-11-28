package clickhouse

import (
	"reflect"
	"testing"

	"github.com/helios-io/helios/internal/model"
)

// The span that recorded ECONNREFUSED says it in words in the trace, with the
// service it called and the address that refused: the target is the errors
// page's, read from the columns, since server.address is not in the span's
// attributes once it is promoted (prod trace 2712563c named only the IP).
func TestFailedSpanSaysItsNetworkCodeInWords(t *testing.T) {
	refused := traceFailure{
		operation: "GET", typ: "ECONNREFUSED", target: "api:4000/api/health/report",
		shape: "connect ECONNREFUSED ?.?.?.?:?", message: "connect ECONNREFUSED 10.0.3.9:4000",
	}
	span := model.TraceSpan{Kind: model.KindClient.String(), Status: model.StatusError.String()}
	got := spanFailure(span, refused)
	want := model.Say("say.failure.refused.at", "target", "api:4000", "address", "10.0.3.9:4000")
	if got == nil || !reflect.DeepEqual(got.Plain, want) {
		t.Fatalf("plain = %+v, want %+v", got, want)
	}

	// A server span's peer is its caller, not what it called.
	span.Kind = model.KindServer.String()
	got = spanFailure(span, refused)
	if want := model.Say("say.failure.refused", "target", "10.0.3.9:4000"); !reflect.DeepEqual(got.Plain, want) {
		t.Errorf("server span plain = %+v", got.Plain)
	}
}
