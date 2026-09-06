package model_test

import (
	"errors"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

func TestAnnotationValidate(t *testing.T) {
	at := time.Date(2026, 9, 6, 14, 0, 0, 0, time.UTC)
	valid := model.Annotation{Text: "rolled back to v41", OccurredAt: at}
	if err := valid.Validate(); err != nil {
		t.Fatalf("Validate = %v, want nil", err)
	}

	blank := valid
	blank.Text = "   "
	if err := blank.Validate(); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("blank text = %v, want ErrInvalid", err)
	}

	untimed := valid
	untimed.OccurredAt = time.Time{}
	if err := untimed.Validate(); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("missing time = %v, want ErrInvalid", err)
	}

	backwards := valid
	end := at.Add(-time.Minute)
	backwards.EndsAt = &end
	if err := backwards.Validate(); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("end before start = %v, want ErrInvalid", err)
	}
}

func TestAnnotationOverlapsIncludesAWindowThatStartedEarlier(t *testing.T) {
	at := time.Date(2026, 9, 6, 14, 0, 0, 0, time.UTC)
	window := model.TimeRange{From: at, To: at.Add(time.Hour)}

	inside := model.Annotation{OccurredAt: at.Add(10 * time.Minute)}
	if !inside.Overlaps(window) {
		t.Fatal("a marker inside the window was excluded")
	}
	before := model.Annotation{OccurredAt: at.Add(-time.Hour)}
	if before.Overlaps(window) {
		t.Fatal("a marker before the window was included")
	}
	// The maintenance that started an hour ago and is still running is exactly
	// the context the chart is missing.
	maintenance := model.Annotation{OccurredAt: at.Add(-time.Hour), EndsAt: ptrTime(at.Add(30 * time.Minute))}
	if !maintenance.Overlaps(window) {
		t.Fatal("an ongoing window annotation was excluded")
	}
}

func ptrTime(t time.Time) *time.Time { return &t }
