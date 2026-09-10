package setup

import (
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/helios-io/helios/internal/ingest"
)

// The live panel's logic, kept as a pure function over the evidence.
//
// Diagnosis is the part of onboarding that is usually left to the reader: a
// spinner that says "waiting for data" is true of every failure as well as of
// success, so the reader learns nothing from it and eventually goes back to the
// documentation. The three questions worth answering are whether anything
// reached HELIOS at all, whether the credential was accepted, and whether the
// payload was readable — which is exactly what the collector already records.

// State is what the panel shows.
type State string

const (
	// StateWaiting means nothing has been seen for this key or service. The
	// request has not reached HELIOS, which usually means the endpoint is not
	// reachable from where the service runs.
	StateWaiting State = "waiting"
	// StateConnected means spans arrived and were stored.
	StateConnected State = "connected"
	// StateKeyRejected means requests arrived and the credential was refused.
	StateKeyRejected State = "key_rejected"
	// StatePayloadRejected means the credential was fine and the body was not.
	StatePayloadRejected State = "payload_rejected"
	// StateThrottled means the key is real, the payload was never read, and
	// the key is over the limit somebody set for it. It is its own state
	// because the fix is different: nothing is wrong with the credential, and
	// the exporter should slow down rather than be reconfigured.
	StateThrottled State = "throttled"
	// StateWrongService means telemetry is arriving on this key under a name
	// nobody was watching — almost always OTEL_SERVICE_NAME left at its
	// default, or set in one place and not the other.
	StateWrongService State = "wrong_service"
)

// Evidence is what the API gathered for one service and key.
type Evidence struct {
	Service string
	// Spans and the timestamps come from the span store: they are the only
	// proof that telemetry was not just accepted but stored.
	Spans       int64
	FirstSeenAt *time.Time
	LastSeenAt  *time.Time
	// Summaries are the ingest counters, in any order.
	Summaries []ingest.Summary
	// AllKeys says the Summaries were read across every key rather than for
	// one. The quick-setup wizard knows the key it just minted and asks for
	// that one; the paste-an-existing-key path has no prefix to ask with, and
	// then a rejection in the counters belongs to whichever key produced it.
	// Attributing one of those to the service being onboarded is how a service
	// that had never sent a byte was told its own key was over quota.
	AllKeys bool
}

// Status is the panel's answer.
type Status struct {
	State   State  `json:"state"`
	Service string `json:"service"`
	// Headline states what is true; Hint says what to do about it. They are
	// separate so the console can show the first large and the second small,
	// and so neither has to be assembled in the browser.
	Headline string `json:"headline"`
	Hint     string `json:"hint,omitempty"`

	Spans       int64      `json:"spans"`
	FirstSeenAt *time.Time `json:"first_seen_at,omitempty"`
	LastSeenAt  *time.Time `json:"last_seen_at,omitempty"`

	// OtherServices is what else this key has been sending, which is the
	// evidence behind StateWrongService.
	OtherServices []string `json:"other_services,omitempty"`
	// OtherKeys names the keys whose rejections were set aside because they
	// could not be attributed to this service. It is reported rather than
	// swallowed: "nothing has arrived, and by the way something on this
	// instance is being refused" is a different sentence from "nothing has
	// arrived", and the second one sends people to look in the wrong place.
	OtherKeys []string `json:"other_keys,omitempty"`
	// Detail is the collector's own last words about a rejection.
	Detail string `json:"detail,omitempty"`
}

// Diagnose turns the evidence into a state.
//
// The order of the checks is the order of certainty, not the order of
// severity: spans in the store prove success even if the same key was rejected
// five minutes ago while somebody was still pasting it.
func Diagnose(e Evidence) Status {
	status := Status{
		State: StateWaiting, Service: e.Service, Spans: e.Spans,
		FirstSeenAt: e.FirstSeenAt, LastSeenAt: e.LastSeenAt,
	}

	var (
		accepted        int64
		otherServices   []string
		otherKeys       []string
		authRejected    *ingest.Summary
		payloadRejected *ingest.Summary
		throttled       *ingest.Summary
	)

	// Whether a rejection is this service's problem.
	//
	// With the counters scoped to one key every row is that key's, so every
	// rejection is attributable. Unscoped, only a row that names this service
	// is: an auth rejection carries no service name at all, because the request
	// was refused before anything was decoded, and a quota rejection names the
	// service that hit the quota. A row that names somebody else's service, or
	// nobody's, is somebody else's outage.
	attributable := func(s ingest.Summary) bool {
		return !e.AllKeys || s.Service == e.Service
	}
	setAside := func(s ingest.Summary) {
		if s.KeyPrefix != "" {
			otherKeys = append(otherKeys, s.KeyPrefix)
		}
	}

	for i, s := range e.Summaries {
		if s.Outcome != ingest.OutcomeAccepted && !attributable(s) {
			setAside(s)
			continue
		}
		switch s.Outcome {
		case ingest.OutcomeAccepted:
			if s.Service == e.Service || s.Service == "" {
				accepted += s.Events
				continue
			}
			otherServices = append(otherServices, s.Service)
		case ingest.OutcomeAuthRejected:
			if authRejected == nil || s.LastAt.After(authRejected.LastAt) {
				authRejected = &e.Summaries[i]
			}
		case ingest.OutcomePayloadRejected:
			if payloadRejected == nil || s.LastAt.After(payloadRejected.LastAt) {
				payloadRejected = &e.Summaries[i]
			}
		case ingest.OutcomeQuotaRejected:
			if throttled == nil || s.LastAt.After(throttled.LastAt) {
				throttled = &e.Summaries[i]
			}
		}
	}
	sort.Strings(otherServices)
	status.OtherServices = otherServices
	otherKeys = dedupe(otherKeys)

	switch {
	case e.Spans > 0:
		status.State = StateConnected
		status.Headline = "Connected. " + plural(e.Spans, "span") + " stored."
		status.Hint = "Open the service to see its traces."

	case accepted > 0:
		// Accepted but not yet queryable: the pipeline batches, and ClickHouse
		// takes a moment. Saying so is better than showing "waiting" to
		// somebody whose spans are already inside the building.
		status.State = StateConnected
		status.Headline = "Spans accepted; they are being written."
		status.Hint = "Give it a few seconds — telemetry is batched before it is stored."

	// Ahead of the two rejections: a throttled key is a working key, and
	// telling somebody to check their credential when the answer is "you are
	// sending too fast" sends them to the wrong screen.
	case throttled != nil:
		status.State = StateThrottled
		status.Headline = "The key is over its quota and requests are being refused."
		status.Hint = "Raise the key's quota in Administration → API keys, or slow the exporter down."
		status.Detail = throttled.Detail

	case authRejected != nil:
		status.State = StateKeyRejected
		status.Headline = "Requests are arriving and the key is being refused."
		status.Hint = "Check that the key was copied whole and that it carries the ingest scope."
		status.Detail = authRejected.Detail

	case payloadRejected != nil:
		status.State = StatePayloadRejected
		status.Headline = "The key was accepted and the payload could not be read."
		status.Hint = "Check the exporter's protocol and its path: HELIOS expects OTLP over HTTP with protobuf or JSON, at /v1/traces, /v1/logs or /v1/metrics."
		status.Detail = payloadRejected.Detail

	case len(otherServices) > 0:
		status.State = StateWrongService
		status.Headline = "Telemetry is arriving on this key under a different service name."
		status.Hint = "Set OTEL_SERVICE_NAME to " + e.Service + ", or watch the name it is already using."

	default:
		status.Headline = "Nothing has arrived yet."
		status.Hint = "Nothing has reached HELIOS on this key. Check that the endpoint is reachable from where the service runs."
		// Only on the waiting path. Once this service is connected or has a
		// rejection of its own, another key's trouble is noise on a screen
		// somebody is reading to fix one thing.
		if len(otherKeys) > 0 {
			status.OtherKeys = otherKeys
			status.Hint += " Requests on another key (" + strings.Join(otherKeys, ", ") +
				") are being refused, which is a different key from this one."
		}
	}
	return status
}

// dedupe sorts and removes repeats. A key with three kinds of rejection would
// otherwise be named three times in one sentence.
func dedupe(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	sort.Strings(in)
	out := in[:1]
	for _, s := range in[1:] {
		if s != out[len(out)-1] {
			out = append(out, s)
		}
	}
	return out
}

func plural(n int64, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return strconv.FormatInt(n, 10) + " " + noun + "s"
}
