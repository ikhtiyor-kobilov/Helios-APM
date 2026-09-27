// Package synthetic asks an endpoint a question on a timer and writes the
// answer down as a span.
//
// Everything else in HELIOS waits for traffic. At three in the morning there is
// none, and "is checkout up" has no answer until the first customer finds out.
// A synthetic check is that first customer, on a schedule: a request to a URL
// the operator names, graded against the status (and optionally a fragment of
// the body) it should return.
//
// The result is a span, filed under a service like any other. That is the
// whole integration: the service list, the RED charts, SLOs, alert rules,
// incidents and the RCA engine already read spans, so a check that starts
// failing is an error rate that rises, with nothing new to wire up.
package synthetic

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// Bounds on a check. The interval floor keeps a list of checks from becoming a
// load test; the timeout ceiling keeps one hung endpoint from holding a worker
// for longer than a scrape cycle.
const (
	MinInterval     = 30 * time.Second
	MaxInterval     = time.Hour
	DefaultTimeout  = 10 * time.Second
	MaxTimeout      = 30 * time.Second
	DefaultService  = "synthetic"
	maxBodyRead     = 64 << 10
	maxExpectedBody = 256
	maxChecks       = 200
)

// Check is one question asked on a timer.
type Check struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	URL    string `json:"url"`
	Method string `json:"method"`
	// ExpectStatus is the status the answer must have. Zero accepts any 2xx
	// or 3xx.
	ExpectStatus int `json:"expect_status,omitempty"`
	// ExpectBody is a fragment the answer's body must contain: a 200 that
	// says "maintenance" is not up.
	ExpectBody      string `json:"expect_body,omitempty"`
	IntervalSeconds int    `json:"interval_seconds"`
	TimeoutMs       int    `json:"timeout_ms"`
	// Service is what the spans are filed under, so a check can stand beside
	// the service it watches or in a service of its own.
	Service     string `json:"service"`
	Environment string `json:"environment,omitempty"`
	Enabled     bool   `json:"enabled"`

	Last      *Result   `json:"last,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Result is one run of a check.
type Result struct {
	At         time.Time `json:"at"`
	DurationMs int64     `json:"duration_ms"`
	// Duration is the exact time taken, for the span. DurationMs is what is
	// stored and shown; a local endpoint answers in well under a millisecond,
	// and a span of zero would read as a request that took no time at all.
	Duration time.Duration `json:"-"`
	Status   int           `json:"status,omitempty"`
	OK       bool          `json:"ok"`
	// Error is why a run failed, in words: "expected 200, got 503".
	Error string `json:"error,omitempty"`
}

// ErrInvalid wraps every validation failure.
var ErrInvalid = model.ErrInvalid

// Normalise fills defaults and trims.
func (c *Check) Normalise() {
	c.Name = strings.TrimSpace(c.Name)
	c.URL = strings.TrimSpace(c.URL)
	c.Method = strings.ToUpper(strings.TrimSpace(c.Method))
	if c.Method == "" {
		c.Method = http.MethodGet
	}
	c.Service = strings.TrimSpace(c.Service)
	if c.Service == "" {
		c.Service = DefaultService
	}
	c.Environment = strings.TrimSpace(c.Environment)
	if c.TimeoutMs == 0 {
		c.TimeoutMs = int(DefaultTimeout / time.Millisecond)
	}
	if c.IntervalSeconds == 0 {
		c.IntervalSeconds = 60
	}
}

// Validate refuses a check that could not run or would run too hard.
func (c Check) Validate() error {
	if c.Name == "" || len(c.Name) > 120 {
		return fmt.Errorf("%w: a check needs a name of at most 120 characters", ErrInvalid)
	}
	u, err := url.Parse(c.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("%w: the URL must be http or https with a host", ErrInvalid)
	}
	if u.User != nil {
		// A password in the URL would be stored, listed and written into
		// every span. Headers are where credentials go, and they are not
		// offered here on purpose.
		return fmt.Errorf("%w: the URL must not carry a user or password", ErrInvalid)
	}
	switch c.Method {
	case http.MethodGet, http.MethodHead:
	default:
		return fmt.Errorf("%w: a check asks with GET or HEAD; it must not change anything", ErrInvalid)
	}
	if c.ExpectStatus != 0 && (c.ExpectStatus < 100 || c.ExpectStatus > 599) {
		return fmt.Errorf("%w: the expected status must be an HTTP status", ErrInvalid)
	}
	if len(c.ExpectBody) > maxExpectedBody {
		return fmt.Errorf("%w: the expected body fragment is longer than %d characters", ErrInvalid, maxExpectedBody)
	}
	interval := time.Duration(c.IntervalSeconds) * time.Second
	if interval < MinInterval || interval > MaxInterval {
		return fmt.Errorf("%w: the interval must be between %s and %s", ErrInvalid, MinInterval, MaxInterval)
	}
	timeout := time.Duration(c.TimeoutMs) * time.Millisecond
	if timeout < 100*time.Millisecond || timeout > MaxTimeout {
		return fmt.Errorf("%w: the timeout must be between 100ms and %s", ErrInvalid, MaxTimeout)
	}
	if timeout >= interval {
		return fmt.Errorf("%w: the timeout must be shorter than the interval", ErrInvalid)
	}
	if c.Service == "" || len(c.Service) > 120 {
		return fmt.Errorf("%w: the service name must be at most 120 characters", ErrInvalid)
	}
	return nil
}

// Due reports whether the check should run at now.
func (c Check) Due(now time.Time) bool {
	if !c.Enabled {
		return false
	}
	if c.Last == nil {
		return true
	}
	return !now.Before(c.Last.At.Add(time.Duration(c.IntervalSeconds) * time.Second))
}

// Probe asks the check's question once.
func Probe(ctx context.Context, client *http.Client, c Check, now func() time.Time) Result {
	timeout := time.Duration(c.TimeoutMs) * time.Millisecond
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	started := now()
	result := Result{At: started}
	finish := func() Result {
		result.Duration = now().Sub(started)
		result.DurationMs = result.Duration.Milliseconds()
		return result
	}

	req, err := http.NewRequestWithContext(ctx, c.Method, c.URL, nil)
	if err != nil {
		result.Error = "the request could not be built: " + err.Error()
		return finish()
	}
	req.Header.Set("User-Agent", "helios-synthetic/1")

	resp, err := client.Do(req)
	if err != nil {
		switch {
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			result.Error = fmt.Sprintf("no answer within %s", timeout)
		default:
			result.Error = "the request failed: " + trimError(err)
		}
		return finish()
	}
	defer resp.Body.Close()
	result.Status = resp.StatusCode

	var body []byte
	if c.ExpectBody != "" {
		body, _ = io.ReadAll(io.LimitReader(resp.Body, maxBodyRead))
	} else {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxBodyRead))
	}

	switch {
	case c.ExpectStatus != 0 && resp.StatusCode != c.ExpectStatus:
		result.Error = fmt.Sprintf("expected %d, got %d", c.ExpectStatus, resp.StatusCode)
	case c.ExpectStatus == 0 && resp.StatusCode >= 400:
		result.Error = fmt.Sprintf("got %d", resp.StatusCode)
	case c.ExpectBody != "" && !strings.Contains(string(body), c.ExpectBody):
		result.Error = fmt.Sprintf("the answer does not contain %q", c.ExpectBody)
	default:
		result.OK = true
	}
	return finish()
}

// trimError keeps the part of a transport error a person can act on; Go's
// wraps repeat the method and the URL the check already names.
func trimError(err error) string {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return urlErr.Err.Error()
	}
	return err.Error()
}

// Span is the run as the rest of HELIOS reads it: a server span under the
// check's service, named after the check, failed when the check failed.
func Span(c Check, r Result) model.Span {
	var span model.Span
	_, _ = rand.Read(span.TraceID[:])
	_, _ = rand.Read(span.SpanID[:])

	target := c.URL
	if u, err := url.Parse(c.URL); err == nil {
		// Without the query string: a token in it would otherwise be copied
		// into every span.
		u.RawQuery, u.Fragment = "", ""
		target = u.String()
	}

	span.Timestamp = r.At.UTC()
	span.ServiceName = c.Service
	span.ServiceInstanceID = "helios-synthetic"
	span.DeploymentEnv = c.Environment
	span.ScopeName = "helios.synthetic"
	span.Name = c.Name
	span.Kind = model.KindServer
	span.DurationNS = uint64(max(r.DurationMs, 0)) * uint64(time.Millisecond)
	if r.Duration > 0 {
		span.DurationNS = uint64(r.Duration)
	}
	span.HTTPMethod = c.Method
	span.HTTPURL = target
	span.HTTPStatusCode = uint16(max(r.Status, 0))
	span.StatusCode = model.StatusOK
	if !r.OK {
		span.StatusCode = model.StatusError
		span.StatusMessage = r.Error
	}
	span.Attributes = map[string]string{
		"synthetic.check.id":   fmt.Sprint(c.ID),
		"synthetic.check.name": c.Name,
	}
	span.ResourceAttributes = map[string]string{
		"service.name":     c.Service,
		"helios.synthetic": "true",
	}
	return span
}
