package model

import "time"

// DatabaseActivity is what a database said about itself over a window, as
// opposed to what its callers saw: where its sessions spent their time, and
// which statements cost it the most, with their plans.
//
// It is read from the events the OpenTelemetry Collector's PostgreSQL
// receiver sends (db.server.query_sample and db.server.top_query, stored as
// log records) under the database's own service.name. Without that receiver
// both lists are empty and Collected is false, which the console says rather
// than drawing an idle database.
type DatabaseActivity struct {
	Range TimeRange `json:"range"`
	// Collected is true when any event of either kind arrived in the window.
	Collected bool `json:"collected"`
	// Samples is the active sessions sampled; WaitStates divide it.
	Samples    uint64      `json:"samples"`
	WaitStates []WaitState `json:"wait_states"`
	Queries    []DBQuery   `json:"queries"`
}

// WaitState is one thing active sessions were waiting on, a classic APM's and
// RDS Performance Insights' "wait state". A session that is active and waits
// on nothing is on the CPU, and is reported as type CPU.
type WaitState struct {
	Type    string  `json:"type"`
	Event   string  `json:"event"`
	Samples uint64  `json:"samples"`
	Share   float64 `json:"share"`
}

// WaitTypeCPU names an active session with no wait event.
const WaitTypeCPU = "CPU"

// DBQuery is one normalized statement as pg_stat_statements counts it. The
// counters are totals since the statistics were last reset, not the window's:
// the receiver reports them that way, and a difference between two of its
// reports is not reliable (one statement can have several entries).
type DBQuery struct {
	QueryID    string  `json:"query_id"`
	Query      string  `json:"query"`
	Calls      uint64  `json:"calls"`
	TotalMs    float64 `json:"total_ms"`
	MeanMs     float64 `json:"mean_ms"`
	Rows       uint64  `json:"rows"`
	BlocksRead uint64  `json:"blocks_read"`
	BlocksHit  uint64  `json:"blocks_hit"`
	// Plan is the receiver's EXPLAIN (FORMAT JSON) of the statement, the
	// latest one in the window; empty when it could not be explained.
	Plan string `json:"plan,omitempty"`
	// Wait is what the statement's active samples waited on most, if any
	// were taken in the window.
	Wait     *WaitState `json:"wait,omitempty"`
	LastSeen time.Time  `json:"last_seen"`
}

// DatabaseActivityFilter selects one database's events.
type DatabaseActivityFilter struct {
	Range       TimeRange
	Environment string
	// Name is the database's service.name, the node's name on the map.
	Name  string
	Limit int
}
