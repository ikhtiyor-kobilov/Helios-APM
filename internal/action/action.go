// Package action hands an approved remediation step to the operator's own
// automation.
//
// HELIOS still runs nothing. A person with the right to act on an incident
// picks one of the steps the playbook recommended and confirms it; this
// package posts that choice, signed, to a runbook endpoint the operator runs —
// a Rundeck job, an Ansible AWX template, a GitHub Actions dispatch, a small
// script behind a reverse proxy. What that endpoint does is the operator's
// decision and the operator's code. What HELIOS guarantees is narrower and
// checkable: the step is one it recommended for this incident, the person was
// allowed to ask, the request was signed, and the answer is on the timeline.
package action

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"
)

// SignatureHeader carries hex(HMAC-SHA256(secret, timestamp + "." + body)).
// The timestamp is inside the MAC so a captured request cannot be replayed
// later with a fresh header.
const (
	SignatureHeader = "X-Helios-Signature"
	TimestampHeader = "X-Helios-Timestamp"
)

// Request is one approved step.
type Request struct {
	// ID is unique per request so the receiver can refuse a duplicate.
	ID         string `json:"id"`
	IncidentID int64  `json:"incident_id"`
	Incident   string `json:"incident_title,omitempty"`
	Service    string `json:"service,omitempty"`

	PlaybookID    string `json:"playbook_id"`
	PlaybookTitle string `json:"playbook_title"`
	// Kind is "step" for a remediation step and "command" for a generated
	// command; exactly one of Step and Command is set.
	Kind    string   `json:"kind"`
	Step    *Step    `json:"step,omitempty"`
	Command *Command `json:"command,omitempty"`

	Note        string    `json:"note,omitempty"`
	RequestedBy string    `json:"requested_by"`
	RequestedAt time.Time `json:"requested_at"`
	// Link points back at the incident, for the receiver's own logs.
	Link string `json:"link,omitempty"`
}

// Step mirrors playbook.Step without importing it into the wire format.
type Step struct {
	Order  int    `json:"order"`
	Action string `json:"action"`
	Why    string `json:"why,omitempty"`
}

// Command mirrors playbook.Command.
type Command struct {
	Label    string `json:"label"`
	Platform string `json:"platform"`
	Command  string `json:"command"`
	Safety   string `json:"safety"`
}

// Result is what the runbook endpoint answered.
type Result struct {
	Status int `json:"status"`
	// Body is the start of the answer, kept for the timeline: "job 4812
	// queued" is worth reading there.
	Body string `json:"body,omitempty"`
}

// Accepted reports whether the endpoint took the request.
func (r Result) Accepted() bool { return r.Status >= 200 && r.Status < 300 }

// Dispatcher posts approved steps to one endpoint.
type Dispatcher struct {
	URL    string
	Secret string
	Client *http.Client
	Now    func() time.Time
}

// ErrNotConfigured is returned by a dispatcher with no endpoint.
var ErrNotConfigured = errors.New("no runbook endpoint is configured")

// Enabled reports whether actions can be sent at all.
func (d *Dispatcher) Enabled() bool { return d != nil && d.URL != "" }

// maxAnswer bounds how much of the endpoint's answer is kept.
const maxAnswer = 512

// Send posts one request. It does not retry: an action is not a notification,
// and running "restart the pool" twice because the first answer was slow is
// worse than asking the person to press it again.
func (d *Dispatcher) Send(ctx context.Context, req Request) (Result, error) {
	if !d.Enabled() {
		return Result{}, ErrNotConfigured
	}
	body, err := json.Marshal(req)
	if err != nil {
		return Result{}, fmt.Errorf("encode action: %w", err)
	}

	now := time.Now
	if d.Now != nil {
		now = d.Now
	}
	timestamp := strconv.FormatInt(now().Unix(), 10)

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, d.URL, bytes.NewReader(body))
	if err != nil {
		return Result{}, fmt.Errorf("build action request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("User-Agent", "helios-actions")
	httpReq.Header.Set(TimestampHeader, timestamp)
	if d.Secret != "" {
		httpReq.Header.Set(SignatureHeader, "sha256="+Sign(d.Secret, timestamp, body))
	}

	client := d.Client
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		return Result{}, fmt.Errorf("the runbook endpoint did not answer: %w", err)
	}
	defer resp.Body.Close()
	answer, _ := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	return Result{Status: resp.StatusCode, Body: string(bytes.TrimSpace(answer))}, nil
}

// Sign is the signature a receiver recomputes to trust a request.
func Sign(secret, timestamp string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(timestamp))
	mac.Write([]byte("."))
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

// Verify is Sign's other half, for a receiver written in Go and for the tests.
func Verify(secret, timestamp string, body []byte, header string) bool {
	const prefix = "sha256="
	if len(header) <= len(prefix) || header[:len(prefix)] != prefix {
		return false
	}
	want := Sign(secret, timestamp, body)
	return hmac.Equal([]byte(want), []byte(header[len(prefix):]))
}
