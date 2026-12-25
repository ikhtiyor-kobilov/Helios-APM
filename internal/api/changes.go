package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/sirius-io/sirius/internal/model"
)

// The change log is what makes a regression explainable rather than
// memorable. A pipeline posts what it did; the timeline and RCA read it back.

// changeBody is the wire form of a change event.
//
// It is not model.ChangeEvent: a webhook must not be able to set the
// identifier or the row's creation time, and `service` reads better than
// `service_name` to whoever writes the curl in a deploy job.
type changeBody struct {
	Kind            string            `json:"kind"`
	Service         string            `json:"service"`
	Environment     string            `json:"env"`
	Version         string            `json:"version"`
	PreviousVersion string            `json:"previous_version"`
	Title           string            `json:"title"`
	Description     string            `json:"description"`
	Author          string            `json:"author"`
	Source          string            `json:"source"`
	CommitSHA       string            `json:"commit_sha"`
	Links           map[string]string `json:"links"`
	Metadata        map[string]string `json:"metadata"`
	OccurredAt      string            `json:"occurred_at"`
}

// handleChanges returns the deploy and config timeline for a window.
func (s *Server) handleChanges(w http.ResponseWriter, r *http.Request) error {
	if s.changes == nil {
		return errChangeLogUnavailable()
	}

	q := r.URL.Query()
	window, err := parseTimeRange(q, s.now())
	if err != nil {
		return err
	}
	limit, err := parseLimit(q)
	if err != nil {
		return err
	}
	kinds, err := parseChangeKinds(q.Get("kind"))
	if err != nil {
		return err
	}

	filter := model.ChangeFilter{
		Range:       window,
		Environment: q.Get("env"),
		Kinds:       kinds,
		Limit:       limit,
	}
	if service := q.Get("service"); service != "" {
		filter.Services = []string{service}
	} else if q.Get("app") != "" {
		// The change log carries no team scope of its own, so the view here
		// is the application alone; changes that name no service apply to
		// every application and stay on the page.
		view, err := s.viewServices(r)
		if err != nil {
			return err
		}
		filter.Services, filter.KeepServiceless = view, true
	}

	changes, err := s.changes.Changes(r.Context(), filter)
	if err != nil {
		return err
	}
	if changes == nil {
		changes = []model.ChangeEvent{}
	}

	writeJSON(w, http.StatusOK, struct {
		Range   model.TimeRange     `json:"range"`
		Changes []model.ChangeEvent `json:"changes"`
	}{window, changes})
	return nil
}

// handleIngestChange records what a pipeline just did.
func (s *Server) handleIngestChange(w http.ResponseWriter, r *http.Request) error {
	if s.changes == nil {
		return errChangeLogUnavailable()
	}

	var body changeBody
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequestBody))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil {
		if errors.Is(err, io.EOF) {
			return badRequest("a change event is required in the request body")
		}
		return badRequest("body: %s", err)
	}
	if err := storableBody(body); err != nil {
		return err
	}

	event, err := body.event(s.now())
	if err != nil {
		return err
	}

	stored, err := s.changes.Insert(r.Context(), event)
	if err != nil {
		return err
	}

	writeJSON(w, http.StatusCreated, stored)
	return nil
}

// event validates the posted body and turns it into a change event.
//
// A deploy job runs at the worst possible moment and its author will not read
// the logs, so every rejection names the field and what it wanted.
func (b changeBody) event(now time.Time) (model.ChangeEvent, error) {
	if strings.TrimSpace(b.Service) == "" {
		return model.ChangeEvent{}, badRequest("service is required")
	}

	kind := b.Kind
	if kind == "" {
		kind = model.ChangeDeploy
	}
	if !model.ValidChangeKind(kind) {
		return model.ChangeEvent{}, badRequest("kind: %q is not one of %s",
			kind, strings.Join(model.ChangeKinds(), ", "))
	}

	// A pipeline that does not send a timestamp is telling us it just
	// happened, which is true often enough to be the useful default.
	occurred := now
	if b.OccurredAt != "" {
		parsed, err := parseTime(b.OccurredAt)
		if err != nil {
			return model.ChangeEvent{}, badRequest("occurred_at: %s", err)
		}
		occurred = parsed
	}

	// The console renders these as links, and whoever may record a deploy is a
	// pipeline: "javascript:" from one would run in the reader's session.
	for label, link := range b.Links {
		parsed, err := url.Parse(link)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return model.ChangeEvent{}, badRequest("links: %q must be an http or https address", label)
		}
	}

	return model.ChangeEvent{
		Kind:            kind,
		Service:         strings.TrimSpace(b.Service),
		Environment:     b.Environment,
		Version:         b.Version,
		PreviousVersion: b.PreviousVersion,
		Title:           b.Title,
		Description:     b.Description,
		Author:          b.Author,
		Source:          b.Source,
		CommitSHA:       b.CommitSHA,
		Links:           b.Links,
		Metadata:        b.Metadata,
		OccurredAt:      occurred,
	}, nil
}

// parseChangeKinds reads the comma-separated kind filter, rejecting a kind
// that could never match anything.
func parseChangeKinds(raw string) ([]string, error) {
	if raw == "" {
		return nil, nil
	}
	kinds := make([]string, 0, 4)
	for _, kind := range strings.Split(raw, ",") {
		kind = strings.TrimSpace(kind)
		if kind == "" {
			continue
		}
		if !model.ValidChangeKind(kind) {
			return nil, badRequest("kind: %q is not one of %s",
				kind, strings.Join(model.ChangeKinds(), ", "))
		}
		kinds = append(kinds, kind)
	}
	return kinds, nil
}

func errChangeLogUnavailable() error {
	return &httpError{
		status:  http.StatusServiceUnavailable,
		code:    codeUnavailable,
		message: "the change log is not available: this server has no control-plane connection",
	}
}
