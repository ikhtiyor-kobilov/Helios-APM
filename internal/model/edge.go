package model

import "time"

// Edge is one observed call between two services: a client span matched to the
// server span it invoked, or a client span whose peer is not instrumented.
//
// It lives in model rather than in the storage layer because the service-graph
// builder produces it and the ClickHouse writer consumes it; neither should
// have to import the other.
type Edge struct {
	Timestamp       time.Time
	ClientService   string
	ServerService   string
	ClientOperation string
	ServerOperation string
	// ConnectionType is http, grpc, db, messaging or unknown. It is taken from
	// the client span, which is the only side that knows how the call was made.
	ConnectionType string
	DeploymentEnv  string
	DurationNS     uint64
	IsError        bool
	// IsTimeout separates the calls that failed by waiting from the ones that
	// failed outright. It is a property of the edge rather than of the
	// services either side: the same dependency can refuse one caller and time
	// another out, and the two have different fixes.
	IsTimeout bool
	TraceID   TraceID
}
