package model

import (
	"fmt"
	"strings"
	"time"
)

// An annotation is a note on the time axis: a deploy nobody logged, a config
// change made by hand, a load test, the moment an incident started.
//
// It lives beside ChangeEvent rather than inside it because the two have
// different authors. A change event is posted by a pipeline and describes a
// version; an annotation is written by a person and describes anything. The
// console overlays both on the same charts without either owning the other.
type Annotation struct {
	ID          int64  `json:"id"`
	Service     string `json:"service,omitempty"`
	Environment string `json:"environment,omitempty"`
	// Kind groups markers so a chart can colour them, and is free text on
	// purpose: the useful ones are the ones a team invents.
	Kind string   `json:"kind,omitempty"`
	Text string   `json:"text"`
	Tags []string `json:"tags,omitempty"`

	AuthorID   int64  `json:"author_id,omitempty"`
	AuthorName string `json:"author,omitempty"`
	// IncidentID links a marker to the outage it belongs to, and is zero for
	// the ordinary "we restarted the cache" note.
	IncidentID int64 `json:"incident_id,omitempty"`

	OccurredAt time.Time `json:"occurred_at"`
	// EndsAt makes an annotation a window rather than a moment — a
	// maintenance, a load test, an incident. Nil is a moment, which the
	// console draws as a line instead of a band.
	EndsAt    *time.Time `json:"ends_at,omitempty"`
	CreatedAt time.Time  `json:"created_at,omitempty"`
}

// Validate refuses a marker that would be undrawable or unreadable.
func (a Annotation) Validate() error {
	if strings.TrimSpace(a.Text) == "" {
		return fmt.Errorf("%w: an annotation needs text", ErrInvalid)
	}
	if a.OccurredAt.IsZero() {
		return fmt.Errorf("%w: an annotation needs a time", ErrInvalid)
	}
	if a.EndsAt != nil && a.EndsAt.Before(a.OccurredAt) {
		return fmt.Errorf("%w: an annotation cannot end before it starts", ErrInvalid)
	}
	return nil
}

// AnnotationFilter is what a chart asks for: the markers inside the window it
// is drawing, for the service it is about.
type AnnotationFilter struct {
	Range TimeRange
	// Service empty means every service, which is what the overview draws.
	Service string
	// Services is the caller's visibility scope, applied on top of Service.
	// Nil means unscoped; an empty non-nil slice means nothing is visible.
	Services    []string
	Environment string
	IncidentID  int64
	Limit       int
}

// Overlaps reports whether the annotation is inside the window a chart is
// drawing. A window annotation counts when any part of it is: a maintenance
// that started before the chart's left edge is exactly the context the chart
// is missing.
func (a Annotation) Overlaps(r TimeRange) bool {
	end := a.OccurredAt
	if a.EndsAt != nil {
		end = *a.EndsAt
	}
	return !a.OccurredAt.After(r.To) && !end.Before(r.From)
}
