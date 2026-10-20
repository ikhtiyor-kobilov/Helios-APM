package clickhouse

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"hash"
	"math"
	"slices"
	"time"

	ch "github.com/ClickHouse/clickhouse-go/v2"

	"github.com/helios-io/helios/internal/model"
)

// Duplicate inserts, made harmless.
//
// The pipeline is at-least-once: a batch whose insert ClickHouse completed
// but whose acknowledgement was lost — a timeout, a connection cut at the
// wrong moment — goes to the WAL and is inserted again on replay. Before this
// every such retry stored its rows twice and counted them twice in every
// rollup.
//
// Each batch now carries an insert_deduplication_token computed from what is
// in it, so the retry of a batch is recognised as the batch it is and dropped
// by ClickHouse — in the table, and, with
// deduplicate_blocks_in_dependent_materialized_views, in every rollup a view
// feeds from it. The tables keep a window of recent tokens (migration 018,
// non_replicated_deduplication_window). The token is the content's, never a
// random id: the first attempt is made from the ring buffer before anything
// is written to the WAL, and the replay must arrive with the same token.

// batchedInsert turns async_insert off for one insert that is already a
// batch, and names it with its deduplication token.
//
// The connection keeps async_insert on for the small writes the API makes,
// where server-side coalescing is what keeps the part count down. The
// collector's writers hand ClickHouse up to HELIOS_BATCH_MAX_SPANS rows at a
// time, and for those the async buffer only adds a wait: with
// wait_for_async_insert the insert returns when the buffer flushes, which
// under load was 2.7s on average and 6.9s at worst for 10,000 spans, all of it
// with the batcher blocked and the ring filling behind it. A synchronous
// insert is acknowledged once the part is written, which is the same
// durability promise the async wait was there to keep.
func batchedInsert(ctx context.Context, token string) context.Context {
	return ch.Context(ctx, ch.WithSettings(ch.Settings{
		"async_insert":               0,
		"insert_deduplication_token": token,
		"deduplicate_blocks_in_dependent_materialized_views": 1,
	}))
}

type tokenHash struct{ h hash.Hash }

func newToken(table string) tokenHash {
	t := tokenHash{h: sha256.New()}
	t.str(table)
	return t
}

func (t tokenHash) str(s string) {
	var n [8]byte
	binary.LittleEndian.PutUint64(n[:], uint64(len(s)))
	t.h.Write(n[:])
	t.h.Write([]byte(s))
}

func (t tokenHash) u64(v uint64) {
	var n [8]byte
	binary.LittleEndian.PutUint64(n[:], v)
	t.h.Write(n[:])
}

func (t tokenHash) at(ts time.Time) { t.u64(uint64(ts.UnixNano())) }

func (t tokenHash) attrs(m map[string]string) {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	t.u64(uint64(len(keys)))
	for _, k := range keys {
		t.str(k)
		t.str(m[k])
	}
}

func (t tokenHash) sum() string { return hex.EncodeToString(t.h.Sum(nil)) }

// spanToken: a span is its trace and span id, and the order of the batch.
func spanToken(table string, spans []model.Span) string {
	t := newToken(table)
	for i := range spans {
		t.h.Write(spans[i].TraceID[:])
		t.h.Write(spans[i].SpanID[:])
	}
	return t.sum()
}

// logToken: a log record has no id of its own, so it is its content.
func logToken(records []model.LogRecord) string {
	t := newToken("logs")
	for i := range records {
		r := &records[i]
		t.at(r.Timestamp)
		t.at(r.ObservedTimestamp)
		t.h.Write(r.TraceID[:])
		t.h.Write(r.SpanID[:])
		t.u64(uint64(r.SeverityNumber))
		t.str(r.ServiceName)
		t.str(r.ServiceInstanceID)
		t.str(r.Body)
		t.attrs(r.Attributes)
	}
	return t.sum()
}

// metricToken: a point is its series and its time and value.
func metricToken(points []model.MetricPoint) string {
	t := newToken("metrics")
	for i := range points {
		p := &points[i]
		t.at(p.Timestamp)
		t.at(p.StartTimestamp)
		t.str(p.Name)
		t.str(p.ServiceName)
		t.str(p.ServiceInstanceID)
		t.attrs(p.Attributes)
		t.u64(math.Float64bits(p.Value))
		t.u64(p.Count)
		t.u64(math.Float64bits(p.Sum))
	}
	return t.sum()
}

// edgeToken: an edge is the call it was matched from.
func edgeToken(edges []model.Edge) string {
	t := newToken("service_edges_raw")
	for i := range edges {
		e := &edges[i]
		t.at(e.Timestamp)
		t.str(e.ClientService)
		t.str(e.ServerService)
		t.str(e.ClientOperation)
		t.str(e.ServerOperation)
		t.u64(e.DurationNS)
		t.h.Write(e.TraceID[:])
	}
	return t.sum()
}
