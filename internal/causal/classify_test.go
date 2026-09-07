package causal

import (
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

func TestClassifyPicksTheMostSpecificType(t *testing.T) {
	cases := []struct {
		name  string
		facts SpanFacts
		want  model.EventType
	}{
		{
			// A pool exhaustion is also a timeout and also an error. Reporting
			// either of the general cases would lose the playbook.
			name:  "pool exhaustion beats timeout",
			facts: SpanFacts{IsError: true, StatusMessage: "timeout acquiring connection from pool exhausted"},
			want:  model.EventPoolExhaustion,
		},
		{
			name:  "context deadline is a timeout",
			facts: SpanFacts{IsError: true, StatusMessage: "context deadline exceeded"},
			want:  model.EventTimeout,
		},
		{
			name:  "504 is a timeout without a message",
			facts: SpanFacts{IsError: true, HTTPStatus: 504},
			want:  model.EventTimeout,
		},
		{
			name:  "connection refused is a dependency failure",
			facts: SpanFacts{IsError: true, Kind: model.KindClient, StatusMessage: "dial tcp: connection refused"},
			want:  model.EventDependencyFailure,
		},
		{
			name:  "a failing redis call is a cache failure",
			facts: SpanFacts{IsError: true, Kind: model.KindClient, DBSystem: "redis"},
			want:  model.EventCacheFailure,
		},
		{
			name:  "a failing broker call is queue lag",
			facts: SpanFacts{IsError: true, Kind: model.KindProducer, MessagingSystem: "kafka"},
			want:  model.EventQueueLag,
		},
		{
			name: "a slow database call is a slow query",
			facts: SpanFacts{
				Kind: model.KindClient, DBSystem: "postgresql",
				DurationNS: 900_000_000, SlowThresholdNS: 500_000_000,
			},
			want: model.EventDBSlowQuery,
		},
		{
			name:  "a failing server span is an error",
			facts: SpanFacts{IsError: true, Kind: model.KindServer, HTTPStatus: 500},
			want:  model.EventError,
		},
		{
			name:  "a healthy server span is a request",
			facts: SpanFacts{Kind: model.KindServer, HTTPStatus: 200},
			want:  model.EventRequest,
		},
		{
			name:  "anything else is a span",
			facts: SpanFacts{Kind: model.KindInternal},
			want:  model.EventSpan,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Classify(tc.facts); got != tc.want {
				t.Fatalf("Classify() = %s, want %s", got, tc.want)
			}
		})
	}
}

// A 502 and a refused connection are the same fact from two sides, and neither
// is a timeout: the dependency did not answer at all.
func TestClassifySeparatesRefusedFromTimedOut(t *testing.T) {
	refused := Classify(SpanFacts{IsError: true, HTTPStatus: 502, Kind: model.KindClient})
	timedOut := Classify(SpanFacts{IsError: true, HTTPStatus: 504, Kind: model.KindClient})
	if refused == timedOut {
		t.Fatalf("502 and 504 both classified as %s", refused)
	}
}

func TestConnectionTypeOf(t *testing.T) {
	cases := map[string]SpanFacts{
		"cache":     {DBSystem: "redis"},
		"db":        {DBSystem: "postgresql"},
		"messaging": {MessagingSystem: "kafka"},
		"http":      {Route: "/checkout"},
		"":          {},
	}
	for want, facts := range cases {
		if got := ConnectionTypeOf(facts); got != want {
			t.Errorf("ConnectionTypeOf(%#v) = %q, want %q", facts, got, want)
		}
	}
}

func TestEventOfRedactsAndIdentifies(t *testing.T) {
	at := time.Date(2026, 9, 6, 10, 42, 3, 0, time.UTC)
	event := EventOf(at,
		SpanFacts{
			Service: "payment", Environment: "production", Kind: model.KindClient,
			IsError: true, StatusMessage: "context deadline exceeded",
			Dependency: "postgres", DBSystem: "postgresql", Route: "/charge",
		},
		"4bf92f3577b34da6a3ce929d0e0e4736", "00f067aa0ba902b7", "",
		"charge failed for ada@example.com",
		map[string]string{"authorization": "Bearer abcdef1234567890", "http.route": "/charge"},
	)

	if event.Type != model.EventTimeout {
		t.Fatalf("type = %s", event.Type)
	}
	if event.ID == "" {
		t.Fatal("no derived identifier")
	}
	if event.Severity != model.SeverityHigh {
		t.Fatalf("severity = %s: a failure is corroborated on its own", event.Severity)
	}
	if event.Component() != "postgres" {
		t.Fatalf("component = %q", event.Component())
	}
	// Redaction is applied here, not by the caller, so no query can forget it.
	if event.Attributes["authorization"] != "<redacted:key>" {
		t.Fatalf("attributes were not redacted: %#v", event.Attributes)
	}
	if event.Message == "charge failed for ada@example.com" {
		t.Fatalf("the message was not redacted: %q", event.Message)
	}
	// The identifiers the layer joins on survive.
	if event.TraceID != "4bf92f3577b34da6a3ce929d0e0e4736" {
		t.Fatalf("trace id was mangled: %q", event.TraceID)
	}
}

// The dialect of a generated diagnostic command is decided by which database
// or broker was actually called. Nothing downstream can recover that from a
// dependency name — "orders" is a Postgres to one team and a MySQL to another
// — so the classifier carries it forward under its OTLP attribute name.
func TestEventOfCarriesTheSystemAttributes(t *testing.T) {
	db := EventOf(time.Now(), SpanFacts{
		Service: "order", Kind: model.KindClient, IsError: true,
		Dependency: "postgres", DBSystem: "postgresql",
	}, "", "", "", "too many connections", nil)
	if db.Attributes["db.system"] != "postgresql" {
		t.Fatalf("db.system = %q, want postgresql: %#v", db.Attributes["db.system"], db.Attributes)
	}

	broker := EventOf(time.Now(), SpanFacts{
		Service: "order", Kind: model.KindClient,
		Dependency: "rabbit", MessagingSystem: "rabbitmq",
	}, "", "", "", "", map[string]string{"http.route": "/charge"})
	if broker.Attributes["messaging.system"] != "rabbitmq" {
		t.Fatalf("messaging.system = %q, want rabbitmq: %#v",
			broker.Attributes["messaging.system"], broker.Attributes)
	}
	// The caller's own attributes are not dropped to make room.
	if broker.Attributes["http.route"] != "/charge" {
		t.Fatalf("the caller's attributes were lost: %#v", broker.Attributes)
	}
}
