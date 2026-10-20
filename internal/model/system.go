package model

import "time"

// StorageStats is ClickHouse's own account of itself: how full its disks
// are, how many parts are waiting to merge, how big each table has grown.
//
// The numbers are the server's, read from its system tables, so they are true
// for the whole server and not only for HELIOS's database; the per-table rows
// are HELIOS's own.
type StorageStats struct {
	Disks []DiskStats `json:"disks"`
	// ActiveParts is the number of parts across HELIOS's tables. ClickHouse
	// refuses inserts into a partition past its parts limit, so a number
	// climbing without falling is a merge backlog on its way to an outage.
	ActiveParts uint64 `json:"active_parts"`
	// Merges and Mutations are the ones running or queued right now.
	Merges    uint64       `json:"merges"`
	Mutations uint64       `json:"mutations"`
	Tables    []TableStats `json:"tables"`
	// Pipeline is the collector's own counters, as it last reported them.
	// Empty when the metric pillar is off or no collector has reported.
	Pipeline []PipelineStream `json:"pipeline"`
}

type DiskStats struct {
	Name       string `json:"name"`
	Path       string `json:"path"`
	FreeBytes  uint64 `json:"free_bytes"`
	TotalBytes uint64 `json:"total_bytes"`
}

type TableStats struct {
	Name  string `json:"name"`
	Rows  uint64 `json:"rows"`
	Bytes uint64 `json:"bytes"`
	Parts uint64 `json:"parts"`
}

// PipelineStream is one collector stream's last report: accepted, dropped,
// lost and so on, by name, and how long ago it was sent.
type PipelineStream struct {
	Instance string             `json:"instance"`
	Stream   string             `json:"stream"`
	At       time.Time          `json:"at"`
	Values   map[string]float64 `json:"values"`
}

// ControlPlaneStats is PostgreSQL's side: the pool this process holds, and
// the two things that make a control plane hang — a transaction that has been
// open too long, and requests waiting on a lock.
type ControlPlaneStats struct {
	PoolMax      int32 `json:"pool_max"`
	PoolTotal    int32 `json:"pool_total"`
	PoolAcquired int32 `json:"pool_acquired"`
	PoolIdle     int32 `json:"pool_idle"`
	// EmptyAcquires counts acquires that had to wait for a connection: the
	// pool's own saturation signal.
	EmptyAcquires int64 `json:"empty_acquires"`
	// OldestTransactionSeconds is the age of the longest-running transaction
	// in HELIOS's database, zero when none is open.
	OldestTransactionSeconds float64 `json:"oldest_transaction_seconds"`
	WaitingLocks             int64   `json:"waiting_locks"`
}
