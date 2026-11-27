package clickhouse

import (
	"strings"
	"testing"

	"github.com/helios-io/helios/internal/model"
)

func row(service, operation, kind, typ, message string, n uint64) model.ErrorClass {
	return model.ErrorClass{Service: service, Operation: operation, Kind: kind, Type: typ, Message: message, Occurrences: n}
}

// fix.md 9: one Redis error is one row. The client span's stack has no line of
// the application's own code; the endpoint's has.
func TestClientSpanFoldsIntoTheEndpointsRow(t *testing.T) {
	const wrong = "WRONGTYPE Operation against a key"
	got := mergeSpansOfOneFailure([]model.ErrorClass{
		row("orders", "HGETALL", "client", "ResponseError", wrong, 335),
		row("orders", "GET /products/<pid>", "server", "ResponseError", wrong, 335),
	})
	if len(got) != 1 || got[0].Operation != "GET /products/<pid>" {
		t.Fatalf("got %+v", got)
	}
	if len(got[0].AlsoOn) != 1 || got[0].AlsoOn[0] != "HGETALL" {
		t.Errorf("the client span's name was lost: %+v", got[0].AlsoOn)
	}
}

// A background job's failing client call has no endpoint to fold into.
func TestClientRowWithNoEndpointStays(t *testing.T) {
	got := mergeSpansOfOneFailure([]model.ErrorClass{row("worker", "POST", "client", "ReadTimeout", "timed out", 5)})
	if len(got) != 1 {
		t.Fatalf("got %+v", got)
	}
}

// fix.md 8 and 9: the row with the most traffic and no message says what failed
// further down, and comes after the row that says what went wrong.
func TestRowNamesTheFailureItReports(t *testing.T) {
	const wrong = "WRONGTYPE"
	classes := []model.ErrorClass{
		row("gateway", "GET", "server", "", "", 679),
		row("orders", "GET /products/<pid>", "server", "ResponseError", wrong, 335),
	}
	classes[1].Location = "app.py:48 · product"
	classes[1].SampleMessage = "WRONGTYPE on key product:42"
	spans := []errorSpan{
		{trace: "t1", span: "a", service: "gateway", operation: "GET"},
		{trace: "t1", span: "b", parent: "a", service: "orders", operation: "GET /products/<pid>", kind: "ResponseError", message: wrong},
		{trace: "t1", span: "c", parent: "b", service: "orders", operation: "HGETALL", kind: "ResponseError", message: wrong},
	}

	got := linkCauses(classes, spans)
	if got[0].Service != "orders" {
		t.Fatalf("the cause is not first: %+v", got)
	}
	if got[0].CausedBy != nil {
		t.Errorf("the cause was given a cause: %+v", got[0].CausedBy)
	}
	cause := got[1].CausedBy
	if cause == nil || cause.Service != "orders" || cause.Type != "ResponseError" || cause.Location != "app.py:48 · product" {
		t.Fatalf("gateway's row does not name the failure: %+v", cause)
	}
	if cause.Share != 1 {
		t.Errorf("share = %v", cause.Share)
	}
	// The key is the shape, `?` for every number; what is shown is the real
	// message the cause's row kept.
	if cause.Message != wrong || cause.Text() != "WRONGTYPE on key product:42" {
		t.Errorf("cause message = %q, shown %q", cause.Message, cause.Text())
	}
}

// A row failing for several reasons is not the symptom of any one of them.
func TestMixedRowIsNotCalledASymptom(t *testing.T) {
	classes := []model.ErrorClass{row("gateway", "GET", "server", "", "", 10)}
	spans := []errorSpan{
		{trace: "t1", span: "a", service: "gateway", operation: "GET"},
		{trace: "t1", span: "b", parent: "a", service: "orders", kind: "A", message: "a"},
		{trace: "t2", span: "c", service: "gateway", operation: "GET"},
		{trace: "t2", span: "d", parent: "c", service: "orders", kind: "B", message: "b"},
		{trace: "t3", span: "e", service: "gateway", operation: "GET"},
		{trace: "t3", span: "f", parent: "e", service: "orders", kind: "C", message: "c"},
	}
	if got := linkCauses(classes, spans); got[0].CausedBy != nil {
		t.Errorf("named one cause of several: %+v", got[0].CausedBy)
	}
}

// fix.md, finding B: a frame of a library is not where to look. The span's own
// code attributes are, when it has them, and otherwise the row says it is a library.
func TestLocationDoesNotPointIntoALibraryWhenItCanHelpIt(t *testing.T) {
	stack := "Traceback (most recent call last):\n" +
		"  File \"/usr/local/lib/python3.12/site-packages/redis/connection.py\", line 616, in read_response\n" +
		"redis.exceptions.ResponseError: WRONGTYPE"

	place := errorPlaceOf(stack, "/app/app.py", "product", "48")
	if place.location != "app.py:48 · product" || place.library {
		t.Errorf("code attributes were not preferred: %+v", place)
	}
	place = errorPlaceOf(stack, "", "", "")
	if !place.library {
		t.Errorf("a library frame was not marked: %+v", place)
	}

	app := "Traceback (most recent call last):\n" +
		"  File \"/app/app.py\", line 48, in product\n" +
		"  File \"/usr/local/lib/python3.12/site-packages/redis/connection.py\", line 616, in read_response\n" +
		"redis.exceptions.ResponseError: WRONGTYPE"
	place = errorPlaceOf(app, "", "", "")
	if place.file != "/app/app.py" || place.line != 48 || place.library {
		t.Errorf("the application's own frame was not found: %+v", place)
	}
}

func TestErrorMessagesLoseLongHexIds(t *testing.T) {
	if !strings.Contains(errorShapeExpr("m"), "[0-9a-fA-F]{8,}") {
		t.Fatal("a hex id would split one failure into a row per request")
	}
}
