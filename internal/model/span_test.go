package model

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestKind_StringMatchesClickHouseEnum(t *testing.T) {
	// These strings are written into an Enum8 column; a mismatch is a silent
	// insert failure, so pin them.
	want := map[Kind]string{
		KindUnspecified: "unspecified",
		KindInternal:    "internal",
		KindServer:      "server",
		KindClient:      "client",
		KindProducer:    "producer",
		KindConsumer:    "consumer",
	}
	for k, w := range want {
		if got := k.String(); got != w {
			t.Errorf("Kind(%d).String() = %q, want %q", k, got, w)
		}
	}
	if got := Kind(99).String(); got != "unspecified" {
		t.Errorf("out-of-range Kind = %q, want unspecified", got)
	}
}

func TestStatusCode_StringMatchesClickHouseEnum(t *testing.T) {
	want := map[StatusCode]string{
		StatusUnset: "unset",
		StatusOK:    "ok",
		StatusError: "error",
	}
	for s, w := range want {
		if got := s.String(); got != w {
			t.Errorf("StatusCode(%d).String() = %q, want %q", s, got, w)
		}
	}
	if got := StatusCode(99).String(); got != "unset" {
		t.Errorf("out-of-range StatusCode = %q, want unset", got)
	}
}

func TestSpan_IsRoot(t *testing.T) {
	root := Span{}
	if !root.IsRoot() {
		t.Error("span with a zero parent is not reported as root")
	}
	child := Span{ParentSpanID: SpanID{1}}
	if child.IsRoot() {
		t.Error("span with a parent is reported as root")
	}
}

func TestSpan_EndTime(t *testing.T) {
	start := time.Date(2026, 8, 30, 14, 22, 10, 0, time.UTC)
	s := Span{Timestamp: start, DurationNS: uint64(310 * time.Millisecond)}

	if got, want := s.EndTime(), start.Add(310*time.Millisecond); !got.Equal(want) {
		t.Errorf("EndTime = %v, want %v", got, want)
	}
}

func TestSpan_ConnectionType(t *testing.T) {
	tests := []struct {
		name string
		span Span
		want string
	}{
		{"database call", Span{DBSystem: "postgresql", HTTPMethod: "GET"}, "db"},
		{"message publish", Span{MessagingSystem: "kafka"}, "messaging"},
		{"rpc call", Span{RPCSystem: "grpc", HTTPMethod: "POST"}, "grpc"},
		{"http call", Span{HTTPMethod: "GET"}, "http"},
		{"nothing identifiable", Span{}, "unknown"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.span.ConnectionType(); got != tt.want {
				t.Errorf("ConnectionType = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestTraceID_String(t *testing.T) {
	id := TraceID{0x01, 0x23, 0x45, 0x67, 0x89, 0xab, 0xcd, 0xef,
		0x01, 0x23, 0x45, 0x67, 0x89, 0xab, 0xcd, 0xef}
	if got, want := id.String(), "0123456789abcdef0123456789abcdef"; got != want {
		t.Errorf("String = %q, want %q", got, want)
	}
	if (TraceID{}).IsZero() != true {
		t.Error("zero TraceID not reported as zero")
	}
}

func TestSpanIsTimeout(t *testing.T) {
	cases := []struct {
		name string
		span Span
		want bool
	}{
		{"gateway timeout by status alone", Span{HTTPStatusCode: 504}, true},
		{"a deadline", Span{StatusCode: StatusError, StatusMessage: "context deadline exceeded"}, true},
		{"upper case", Span{StatusCode: StatusError, StatusMessage: "Read Timed Out"}, true},
		// Refused is not timed out. They are the two halves of nearly every
		// cascade and the fix is in a different place for each.
		{"refused", Span{StatusCode: StatusError, StatusMessage: "connection refused"}, false},
		// A successful span that happens to mention the word is not a timeout:
		// an operation named "GET /config/timeout" answers fine every day.
		{"the word in a healthy span", Span{StatusMessage: "timeout configured"}, false},
		{"nothing at all", Span{}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.span.IsTimeout(); got != tc.want {
				t.Fatalf("IsTimeout() = %v, want %v", got, tc.want)
			}
		})
	}
}

// The console decides the same thing for a waterfall row, in TypeScript, from
// the same list. Two definitions of "timeout" is how a trace view and an
// incident page come to disagree about the same span.
func TestTimeoutWordsMatchTheConsole(t *testing.T) {
	source, err := os.ReadFile(filepath.Join("..", "..", "web", "console", "src", "trace", "waterfall.ts"))
	if err != nil {
		t.Skipf("console source unavailable: %v", err)
	}
	for _, word := range TimeoutWords {
		if !strings.Contains(string(source), "'"+word+"'") {
			t.Errorf("the console's timeout vocabulary is missing %q", word)
		}
	}
}
