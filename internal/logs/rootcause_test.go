package logs

import (
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

func TestParseFrames_FindsTheApplicationFrameInEachLanguage(t *testing.T) {
	cases := []struct {
		name, text, file string
		line             int
	}{
		{
			name: "go",
			text: "panic: boom\n\ngoroutine 1 [running]:\nmain.(*Server).place(...)\n\t/src/app/orders.go:42 +0x1d\nnet/http.HandlerFunc.ServeHTTP(...)\n\t/usr/local/go/src/net/http/server.go:2136 +0x29",
			file: "/src/app/orders.go", line: 42,
		},
		{
			name: "java",
			text: "java.lang.IllegalStateException: no stock\n\tat java.base/java.util.Objects.requireNonNull(Objects.java:233)\n\tat com.acme.Orders.place(Orders.java:88)",
			file: "Orders.java", line: 88,
		},
		{
			name: "python",
			text: "Traceback (most recent call last):\n  File \"/app/main.py\", line 10, in handle\n    place()\n  File \"/app/orders.py\", line 12, in place\n    raise ValueError()\nValueError",
			file: "/app/orders.py", line: 12,
		},
		{
			name: "node",
			text: "Error: no stock\n    at Object.place (/app/src/orders.js:12:5)\n    at Layer.handle (/app/node_modules/express/lib/router/layer.js:95:5)",
			file: "/app/src/orders.js", line: 12,
		},
		{
			name: "node in a library first",
			text: "Error: timeout\n    at Socket.<anonymous> (/app/node_modules/pg/lib/client.js:132:17)\n    at async place (/app/src/orders.ts:30:9)",
			file: "/app/src/orders.ts", line: 30,
		},
		{
			name: "dotnet",
			text: "System.InvalidOperationException: no stock\n   at Acme.Orders.Place() in /src/Orders.cs:line 42",
			file: "/src/Orders.cs", line: 42,
		},
		{
			name: "escaped newlines",
			text: `Error: x\n    at place (/app/src/orders.js:7:1)`,
			file: "/app/src/orders.js", line: 7,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			frame, ok := Culprit(ParseFrames(tc.text))
			if !ok {
				t.Fatal("no frame found")
			}
			if frame.File != tc.file || frame.Line != tc.line {
				t.Fatalf("culprit = %s:%d, want %s:%d", frame.File, frame.Line, tc.file, tc.line)
			}
		})
	}
}

func TestParseFrames_IgnoresPlainText(t *testing.T) {
	if frames := ParseFrames("user 42 logged in at 10:31"); len(frames) != 0 {
		t.Fatalf("frames = %v, want none", frames)
	}
}

func span(id, parent byte, service, status string, start int) model.TraceSpan {
	s := model.TraceSpan{
		SpanID: model.SpanID{id}, Service: service, Operation: service + "-op",
		Status: status, Start: time.Unix(int64(start), 0),
	}
	if parent != 0 {
		s.ParentSpanID = model.SpanID{parent}
	}
	return s
}

func TestFindOrigin_PicksTheDeepestFailure(t *testing.T) {
	spans := []model.TraceSpan{
		span(1, 0, "gateway", "error", 0),
		span(2, 1, "orders", "error", 1),
		span(3, 2, "postgres", "error", 2),
		span(4, 1, "auth", "ok", 1),
	}
	origin, ok := FindOrigin(spans, model.SpanID{})
	if !ok {
		t.Fatal("no origin")
	}
	if origin.Span.Service != "postgres" {
		t.Fatalf("origin = %s, want postgres", origin.Span.Service)
	}
	if len(origin.Chain) != 3 || origin.Chain[0].Service != "gateway" {
		t.Fatalf("chain = %+v, want gateway → orders → postgres", origin.Chain)
	}
}

func TestFindOrigin_PrefersTheSubtreeOfTheLine(t *testing.T) {
	spans := []model.TraceSpan{
		span(1, 0, "gateway", "error", 0),
		span(2, 1, "billing", "error", 1),
		span(3, 1, "orders", "error", 2),
	}
	origin, _ := FindOrigin(spans, model.SpanID{3})
	if origin.Span.Service != "orders" {
		t.Fatalf("origin = %s, want orders", origin.Span.Service)
	}
	origin, _ = FindOrigin(spans, model.SpanID{})
	if origin.Span.Service != "billing" {
		t.Fatalf("without a hint origin = %s, want the earliest, billing", origin.Span.Service)
	}
}

func TestFindOrigin_NoFailureIsNoOrigin(t *testing.T) {
	if _, ok := FindOrigin([]model.TraceSpan{span(1, 0, "a", "ok", 0)}, model.SpanID{}); ok {
		t.Fatal("found an origin in a healthy trace")
	}
}

func TestFindOrigin_A5xxAnErrorRuleClearedIsNoFailure(t *testing.T) {
	cleared := span(1, 0, "gateway", "unset", 0)
	cleared.HTTPStatusCode = 503
	cleared.Attributes = map[string]string{model.ErrorRuleAttribute: "3"}
	if _, ok := FindOrigin([]model.TraceSpan{cleared}, model.SpanID{}); ok {
		t.Fatal("a 503 the error rules cleared was taken for the failure")
	}
}

func TestFirstBad(t *testing.T) {
	at := func(i int) time.Time { return time.Unix(int64(i*900), 0) }
	points := []model.LogVolumePoint{
		{Timestamp: at(0)}, {Timestamp: at(1)}, {Timestamp: at(2)},
		{Timestamp: at(3), Total: 4}, {Timestamp: at(4)}, {Timestamp: at(5), Total: 6},
	}
	first, isNew, total := FirstBad(points)
	if !first.Equal(at(3)) || !isNew || total != 10 {
		t.Fatalf("FirstBad = %v %v %d", first, isNew, total)
	}
	points[0].Total = 1
	if _, isNew, _ := FirstBad(points); isNew {
		t.Fatal("a pattern present from the first bucket was called new")
	}
}
