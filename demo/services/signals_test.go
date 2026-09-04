package main

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"
)

// recordingHandler counts what reached it and can be made to fail.
type recordingHandler struct {
	records []slog.Record
	err     error
	minimum slog.Level
}

func (h *recordingHandler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= h.minimum
}

func (h *recordingHandler) Handle(_ context.Context, record slog.Record) error {
	h.records = append(h.records, record)
	return h.err
}

func (h *recordingHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *recordingHandler) WithGroup(string) slog.Handler      { return h }

func record(level slog.Level, message string) slog.Record {
	return slog.NewRecord(time.Now(), level, message, 0)
}

func TestTeeHandler_WritesToBoth(t *testing.T) {
	local := &recordingHandler{minimum: slog.LevelInfo}
	remote := &recordingHandler{minimum: slog.LevelInfo}
	tee := &teeHandler{local: local, remote: remote}

	if err := tee.Handle(context.Background(), record(slog.LevelInfo, "served")); err != nil {
		t.Fatalf("Handle: %v", err)
	}

	if len(local.records) != 1 || len(remote.records) != 1 {
		t.Fatalf("local %d records, remote %d; want one each", len(local.records), len(remote.records))
	}
}

func TestTeeHandler_ExportFailureDoesNotStopTheContainerLog(t *testing.T) {
	// The container log is where somebody looks when the export is what is
	// broken, so an export error must never cost the local line.
	local := &recordingHandler{minimum: slog.LevelInfo}
	remote := &recordingHandler{minimum: slog.LevelInfo, err: errors.New("collector unreachable")}
	tee := &teeHandler{local: local, remote: remote}

	if err := tee.Handle(context.Background(), record(slog.LevelError, "boom")); err != nil {
		t.Fatalf("Handle returned %v; an export failure is not the caller's problem", err)
	}
	if len(local.records) != 1 {
		t.Fatalf("local received %d records, want 1", len(local.records))
	}
}

func TestTeeHandler_EnabledIfEitherSideIs(t *testing.T) {
	// The exporter may want debug while the container log is at info. Asking
	// only the local one would silently drop what the export was configured for.
	local := &recordingHandler{minimum: slog.LevelInfo}
	remote := &recordingHandler{minimum: slog.LevelDebug}
	tee := &teeHandler{local: local, remote: remote}

	if !tee.Enabled(context.Background(), slog.LevelDebug) {
		t.Error("debug was disabled even though the exporter wanted it")
	}
}

func TestTeeHandler_SkipsTheLocalSideBelowItsLevel(t *testing.T) {
	local := &recordingHandler{minimum: slog.LevelWarn}
	remote := &recordingHandler{minimum: slog.LevelDebug}
	tee := &teeHandler{local: local, remote: remote}

	if err := tee.Handle(context.Background(), record(slog.LevelInfo, "chatter")); err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if len(local.records) != 0 {
		t.Errorf("local received a record below its level")
	}
	if len(remote.records) != 1 {
		t.Errorf("remote received %d records, want 1", len(remote.records))
	}
}
