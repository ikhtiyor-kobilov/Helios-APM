// Package model holds the HELIOS domain types.
//
// One Span type is shared by the receiver, the pipeline and the storage layer.
// The alternative — a decode struct, a pipeline struct and a row struct — would
// mean three places to keep in step every time a semantic convention is added.
package model

import (
	"encoding/hex"
	"strings"
	"time"
)

// Kind mirrors OTLP SpanKind. The numeric values match the ClickHouse Enum8 in
// migration 001, so a change here is a schema change.
type Kind uint8

const (
	KindUnspecified Kind = 0
	KindInternal    Kind = 1
	KindServer      Kind = 2
	KindClient      Kind = 3
	KindProducer    Kind = 4
	KindConsumer    Kind = 5
)

var kindNames = [...]string{
	"unspecified", "internal", "server", "client", "producer", "consumer",
}

func (k Kind) String() string {
	if int(k) >= len(kindNames) {
		return "unspecified"
	}
	return kindNames[k]
}

// StatusCode mirrors OTLP Status.Code and the ClickHouse Enum8.
type StatusCode uint8

const (
	StatusUnset StatusCode = 0
	StatusOK    StatusCode = 1
	StatusError StatusCode = 2
)

var statusNames = [...]string{"unset", "ok", "error"}

func (s StatusCode) String() string {
	if int(s) >= len(statusNames) {
		return "unset"
	}
	return statusNames[s]
}

// TraceID is a 16-byte W3C trace identifier.
type TraceID [16]byte

func (t TraceID) String() string { return hex.EncodeToString(t[:]) }
func (t TraceID) IsZero() bool   { return t == TraceID{} }
func (t TraceID) Bytes() []byte  { b := t; return b[:] }

// SpanID is an 8-byte W3C span identifier. A zero SpanID in ParentSpanID means
// the span is the root of its trace.
type SpanID [8]byte

func (s SpanID) String() string { return hex.EncodeToString(s[:]) }
func (s SpanID) IsZero() bool   { return s == SpanID{} }
func (s SpanID) Bytes() []byte  { b := s; return b[:] }

// Event is a timestamped annotation inside a span.
type Event struct {
	Timestamp  time.Time
	Name       string
	Attributes map[string]string
}

// Link points at a span in another trace.
type Link struct {
	TraceID TraceID `json:"trace_id"`
	SpanID  SpanID  `json:"span_id"`
}

// Span is one unit of work, flattened from OTLP.
//
// Semantic-convention fields are promoted out of Attributes to match the typed
// ClickHouse columns; the map keeps everything else. A promoted attribute is
// removed from the map so it is not stored twice.
type Span struct {
	Timestamp    time.Time
	TraceID      TraceID
	SpanID       SpanID
	ParentSpanID SpanID
	TraceFlags   uint8

	ServiceName       string
	ServiceVersion    string
	ServiceInstanceID string
	DeploymentEnv     string

	ScopeName    string
	ScopeVersion string

	Name          string
	Kind          Kind
	DurationNS    uint64
	StatusCode    StatusCode
	StatusMessage string

	HTTPMethod     string
	HTTPRoute      string
	HTTPURL        string
	HTTPStatusCode uint16

	RPCSystem  string
	RPCService string
	RPCMethod  string

	DBSystem    string
	DBName      string
	DBOperation string
	DBStatement string

	MessagingSystem    string
	MessagingOperation string

	PeerService string
	NetPeerName string

	Attributes         map[string]string
	ResourceAttributes map[string]string

	Events []Event
	Links  []Link

	// SampledOut marks a span the tail sampler did not keep. It is still
	// written, to a table that stores nothing and feeds the rollups, so the
	// counts an error rate or an SLO is computed from are every span's and not
	// only the kept ones'. Never set on a span read back from storage.
	SampledOut bool `json:"-"`
}

// IsRoot reports whether this span starts its trace.
func (s *Span) IsRoot() bool { return s.ParentSpanID.IsZero() }

// IsError reports whether this span failed.
func (s *Span) IsError() bool { return s.StatusCode == StatusError }

// TimeoutWords is the vocabulary that makes a failure a timeout.
//
// It lives in model because three layers need the same answer — the service
// graph labelling an edge, the classifier labelling an event, and the SQL that
// counts them — and "what counts as a timeout" having two definitions is how a
// dashboard and an incident page come to disagree.
var TimeoutWords = []string{
	"timeout", "timed out", "deadline exceeded", "context deadline",
	"read timed out", "etimedout", "operation timed out",
}

// IsTimeout reports whether this span failed by waiting.
//
// A gateway timeout is one by its status alone; everything else is read from
// the status message, which is the only place a client library records it.
func (s *Span) IsTimeout() bool {
	if s.HTTPStatusCode == 504 {
		return true
	}
	if !s.IsError() {
		return false
	}
	return containsAnyFold(s.StatusMessage, TimeoutWords)
}

func containsAnyFold(haystack string, words []string) bool {
	if haystack == "" {
		return false
	}
	lower := strings.ToLower(haystack)
	for _, word := range words {
		if strings.Contains(lower, word) {
			return true
		}
	}
	return false
}

// Duration returns the span duration.
func (s *Span) Duration() time.Duration { return time.Duration(s.DurationNS) }

// EndTime returns when the span finished.
func (s *Span) EndTime() time.Time { return s.Timestamp.Add(s.Duration()) }

// ConnectionType classifies the outbound call a client span represents. The
// service graph uses it to label edges.
func (s *Span) ConnectionType() string {
	switch {
	case s.DBSystem != "":
		return "db"
	case s.MessagingSystem != "":
		return "messaging"
	case s.RPCSystem != "":
		return "grpc"
	case s.HTTPMethod != "":
		return "http"
	default:
		return "unknown"
	}
}
