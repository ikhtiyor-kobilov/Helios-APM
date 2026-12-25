// Package pipeline moves telemetry from the OTLP receiver to storage: a bounded
// ring buffer, a write-ahead log for overflow, tail sampling and batching.
//
// Every stage is generic over the record type. Spans, logs and metric points
// have the same durability problem — a burst must not be dropped and a sink
// outage must not lose what was already accepted — and solving it three times
// would mean three chances to get the crash path subtly wrong.
package pipeline

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/gob"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"
)

// ErrWALFull is returned when the log has reached its configured size limit.
// The caller must shed load: there is nowhere left to put the records.
var ErrWALFull = errors.New("write-ahead log is full")

const (
	// recordHeaderSize is 4 bytes of payload length plus 4 bytes of CRC32.
	recordHeaderSize = 8

	defaultSegmentBytes = 64 << 20
	segmentSuffix       = ".wal"
	segmentPattern      = "%020d" + segmentSuffix
)

// crcTable uses Castagnoli, which has hardware support on amd64 and arm64.
var crcTable = crc32.MakeTable(crc32.Castagnoli)

// WALOptions configures a WAL.
type WALOptions struct {
	Dir string
	// MaxBytes caps the whole log. Appends past it fail with ErrWALFull.
	MaxBytes int64
	// SegmentBytes is the rotation threshold for one file. Segments exist so
	// that replay can delete what it has consumed without rewriting a file.
	SegmentBytes int64
}

// WAL is a segmented, append-only log of record batches.
//
// It replaces a message broker in the SIRIUS pipeline: when the ring buffer
// fills, records spill here instead of being dropped, and a crash loses only
// what was never accepted. Records are self-contained, so a torn write at the tail
// costs one batch rather than the segment.
//
// Encoding is gob. The hot path never touches the WAL — it is the overflow and
// crash path — so a compact hand-rolled format would buy little and cost the
// ability to evolve the record type without a versioned decoder.
type WAL[T any] struct {
	dir          string
	maxBytes     int64
	segmentBytes int64

	mu      sync.Mutex
	file    *os.File
	writer  *bufio.Writer
	segSeq  uint64
	segSize int64
	total   int64
	closed  bool

	// corrupt counts the segments replay found a bad checksum in. What
	// followed the bad record was discarded with it, and an operator must be
	// able to see that it happened: a WAL that silently truncates is a data
	// loss with no trace.
	corrupt atomic.Uint64
}

// Corruptions is how many segments replay has cut short at a bad checksum
// since the log was opened.
func (w *WAL[T]) Corruptions() uint64 { return w.corrupt.Load() }

// OpenWAL opens or creates a log in dir, adopting any segments already there.
func OpenWAL[T any](opts WALOptions) (*WAL[T], error) {
	if opts.Dir == "" {
		return nil, errors.New("wal: Dir is required")
	}
	if opts.SegmentBytes <= 0 {
		opts.SegmentBytes = defaultSegmentBytes
	}
	// Telemetry waits here in the clear, so only this user may list it.
	if err := os.MkdirAll(opts.Dir, 0o750); err != nil {
		return nil, fmt.Errorf("wal: create %s: %w", opts.Dir, err)
	}

	w := &WAL[T]{
		dir:          opts.Dir,
		maxBytes:     opts.MaxBytes,
		segmentBytes: opts.SegmentBytes,
	}

	segments, err := w.segments()
	if err != nil {
		return nil, err
	}
	for _, s := range segments {
		info, err := os.Stat(s)
		if err != nil {
			return nil, fmt.Errorf("wal: stat %s: %w", s, err)
		}
		w.total += info.Size()
		if seq, ok := sequenceOf(s); ok && seq >= w.segSeq {
			w.segSeq = seq + 1
		}
	}

	return w, nil
}

// Append writes one batch as a single record. An empty batch is a no-op.
//
// The record is flushed and fsynced before Append returns: a batch that reached
// the WAL must survive a crash, otherwise the WAL would be decoration. One
// fsync per batch is the "batched fsync" the design calls for — batches are
// thousands of records.
func (w *WAL[T]) Append(batch []T) error {
	if len(batch) == 0 {
		return nil
	}

	payload, err := encodeBatch(batch)
	if err != nil {
		return err
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	if w.closed {
		return errors.New("wal: closed")
	}

	recordSize := int64(recordHeaderSize + len(payload))
	if w.maxBytes > 0 && w.total+recordSize > w.maxBytes {
		return fmt.Errorf("wal: %d bytes used of %d: %w", w.total, w.maxBytes, ErrWALFull)
	}

	if w.file == nil || w.segSize+recordSize > w.segmentBytes {
		if err := w.rotateLocked(); err != nil {
			return err
		}
	}

	var header [recordHeaderSize]byte
	binary.LittleEndian.PutUint32(header[0:4], uint32(len(payload)))
	binary.LittleEndian.PutUint32(header[4:8], crc32.Checksum(payload, crcTable))

	if _, err := w.writer.Write(header[:]); err != nil {
		return fmt.Errorf("wal: write header: %w", err)
	}
	if _, err := w.writer.Write(payload); err != nil {
		return fmt.Errorf("wal: write payload: %w", err)
	}
	if err := w.writer.Flush(); err != nil {
		return fmt.Errorf("wal: flush: %w", err)
	}
	if err := w.file.Sync(); err != nil {
		return fmt.Errorf("wal: sync: %w", err)
	}

	w.segSize += recordSize
	w.total += recordSize
	return nil
}

// Replay hands every stored batch to fn in write order and deletes each segment
// once fn has accepted all of it.
//
// If fn returns an error, replay stops and every remaining segment is kept, so
// a sink outage does not destroy the buffered records. fn may therefore see a
// batch twice. The batcher flushes a replayed batch unchanged, and the
// ClickHouse writers name each insert by its content
// (insert_deduplication_token, storage/clickhouse/dedup.go), so a batch
// inserted twice is stored and counted once.
func (w *WAL[T]) Replay(fn func([]T) error) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.closed {
		return errors.New("wal: closed")
	}

	// Close the active segment so it can be read and removed like the rest.
	if err := w.closeSegmentLocked(); err != nil {
		return err
	}

	segments, err := w.segments()
	if err != nil {
		return err
	}

	for _, path := range segments {
		corrupt, err := replaySegment(path, fn)
		if err != nil {
			return err
		}
		if corrupt {
			w.corrupt.Add(1)
		}

		info, statErr := os.Stat(path)
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("wal: remove %s: %w", path, err)
		}
		if statErr == nil {
			w.total -= info.Size()
			if w.total < 0 {
				w.total = 0
			}
		}
	}

	return nil
}

// Size reports the bytes currently held by the log.
func (w *WAL[T]) Size() int64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.total
}

// Close flushes and closes the active segment. Stored records remain on disk.
func (w *WAL[T]) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.closed {
		return nil
	}
	w.closed = true
	return w.closeSegmentLocked()
}

func (w *WAL[T]) rotateLocked() error {
	if err := w.closeSegmentLocked(); err != nil {
		return err
	}

	path := filepath.Join(w.dir, fmt.Sprintf(segmentPattern, w.segSeq))
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("wal: open segment %s: %w", path, err)
	}

	w.file = file
	w.writer = bufio.NewWriterSize(file, 1<<16)
	w.segSize = 0
	w.segSeq++
	return nil
}

func (w *WAL[T]) closeSegmentLocked() error {
	if w.file == nil {
		return nil
	}
	flushErr := w.writer.Flush()
	syncErr := w.file.Sync()
	closeErr := w.file.Close()

	w.file, w.writer, w.segSize = nil, nil, 0

	return errors.Join(flushErr, syncErr, closeErr)
}

func (w *WAL[T]) segments() ([]string, error) {
	matches, err := filepath.Glob(filepath.Join(w.dir, "*"+segmentSuffix))
	if err != nil {
		return nil, fmt.Errorf("wal: list segments: %w", err)
	}
	// Zero-padded names sort lexicographically in write order.
	sort.Strings(matches)
	return matches, nil
}

// replaySegment reports whether it stopped at a corrupt record.
func replaySegment[T any](path string, fn func([]T) error) (bool, error) {
	file, err := os.Open(path)
	if err != nil {
		return false, fmt.Errorf("wal: open %s: %w", path, err)
	}
	defer file.Close()

	reader := bufio.NewReaderSize(file, 1<<16)
	var header [recordHeaderSize]byte

	for {
		if _, err := io.ReadFull(reader, header[:]); err != nil {
			// A short or absent header is the normal end of a segment, and
			// also what a crash mid-write leaves behind. Both mean "stop".
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return false, nil
			}
			return false, fmt.Errorf("wal: read %s: %w", path, err)
		}

		length := binary.LittleEndian.Uint32(header[0:4])
		want := binary.LittleEndian.Uint32(header[4:8])

		payload := make([]byte, length)
		if _, err := io.ReadFull(reader, payload); err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return false, nil // torn tail
			}
			return false, fmt.Errorf("wal: read %s: %w", path, err)
		}

		if crc32.Checksum(payload, crcTable) != want {
			// Everything after a corrupt record is untrustworthy: the length
			// prefix that positions the next header came from the same bytes.
			return true, nil
		}

		batch, err := decodeBatch[T](payload)
		if err != nil {
			return false, fmt.Errorf("wal: decode record in %s: %w", path, err)
		}
		if err := fn(batch); err != nil {
			return false, err
		}
	}
}

func encodeBatch[T any](batch []T) ([]byte, error) {
	var buf bytes.Buffer
	if err := gob.NewEncoder(&buf).Encode(batch); err != nil {
		return nil, fmt.Errorf("wal: encode batch: %w", err)
	}
	return buf.Bytes(), nil
}

func decodeBatch[T any](payload []byte) ([]T, error) {
	var batch []T
	if err := gob.NewDecoder(bytes.NewReader(payload)).Decode(&batch); err != nil {
		return nil, err
	}
	return batch, nil
}

func sequenceOf(path string) (uint64, bool) {
	base := filepath.Base(path)
	var seq uint64
	if _, err := fmt.Sscanf(base, segmentPattern, &seq); err != nil {
		return 0, false
	}
	return seq, true
}
