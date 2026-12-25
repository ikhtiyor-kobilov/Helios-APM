// Package synthetic runs HTTP checks from inside SIRIUS: availability that does
// not depend on anybody using the service.
//
// Every other signal here is a by-product of real traffic, so a service nobody
// called at 03:00 looks exactly like a service that was down at 03:00. A check
// asks on a schedule and records whether the answer was the expected one; the
// alert evaluator then reads availability over its window like any metric.
package synthetic

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Check is one URL asked on a schedule.
type Check struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	URL    string `json:"url"`
	Method string `json:"method"`
	// ExpectStatus is the one status that passes. Zero accepts any 2xx or 3xx.
	ExpectStatus int `json:"expect_status"`
	// Contains, when set, must appear in the first megabyte of the body: a 200
	// from a maintenance page is not the service being up.
	Contains        string `json:"contains"`
	IntervalSeconds int    `json:"interval_seconds"`
	TimeoutMS       int    `json:"timeout_ms"`
	Enabled         bool   `json:"enabled"`
	// Service and Environment attribute the check to what it is about, for
	// scoping and for an alert's fingerprint. Both optional.
	Service     string `json:"service"`
	Environment string `json:"environment"`
}

// Result is one run of a check.
type Result struct {
	CheckID    int64     `json:"check_id"`
	At         time.Time `json:"at"`
	OK         bool      `json:"ok"`
	Status     int       `json:"status,omitempty"`
	DurationMS float64   `json:"duration_ms"`
	Error      string    `json:"error,omitempty"`
	// CertExpiresAt is the end of the server certificate's validity. Nil over
	// plain http and when no certificate was read.
	CertExpiresAt *time.Time `json:"cert_expires_at,omitempty"`
}

// Summary is a check's recent record, for the list.
type Summary struct {
	CheckID    int64     `json:"check_id"`
	Runs       int       `json:"runs"`
	Failures   int       `json:"failures"`
	AvgMS      float64   `json:"avg_ms"`
	LastAt     time.Time `json:"last_at"`
	LastOK     bool      `json:"last_ok"`
	LastStatus int       `json:"last_status,omitempty"`
	LastError  string    `json:"last_error,omitempty"`
	// CertExpiresAt is from the latest run that read a certificate, so one
	// timeout does not hide the date.
	CertExpiresAt *time.Time `json:"cert_expires_at,omitempty"`
}

const (
	DefaultInterval = time.Minute
	DefaultTimeout  = 5 * time.Second
	// DefaultRetention is how long results are kept: a week covers "was it
	// down last Tuesday" and keeps a minute check at ten thousand rows.
	DefaultRetention = 7 * 24 * time.Hour
	// maxBody is how much of a response is read for Contains.
	maxBody = 1 << 20
)

// Due reports whether a check last run at `last` should run now.
func Due(check Check, last, now time.Time) bool {
	interval := time.Duration(check.IntervalSeconds) * time.Second
	if interval <= 0 {
		interval = DefaultInterval
	}
	return last.IsZero() || !now.Before(last.Add(interval))
}

// Prober runs one check.
type Prober struct{ client *http.Client }

// NewProber builds a prober whose connections refuse link-local addresses.
func NewProber() *Prober {
	dialer := &net.Dialer{
		Timeout: DefaultTimeout,
		// Checked on the address actually dialled, after DNS: a name that
		// resolves to the metadata endpoint is refused the same as the IP.
		Control: func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			return refuseLinkLocal(net.ParseIP(host))
		},
	}
	transport := &http.Transport{
		DialContext:         dialer.DialContext,
		TLSHandshakeTimeout: DefaultTimeout,
		DisableKeepAlives:   true,
	}
	return &Prober{client: &http.Client{Transport: transport}}
}

// refuseLinkLocal keeps a check off the cloud metadata service: a URL typed by
// an editor and fetched from inside the deployment would otherwise hand the
// instance's credentials to whoever can read the result.
func refuseLinkLocal(ip net.IP) error {
	if ip != nil && (ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast()) {
		return fmt.Errorf("link-local address %s is not probed", ip)
	}
	return nil
}

// Probe runs the check once. It never returns an error: a failure to connect
// is a failed check, which is the thing being measured.
//
// The result is a named return so the deferred duration lands in what the
// caller receives; on an unnamed one it would set a copy and always read 0.
func (p *Prober) Probe(ctx context.Context, check Check) (result Result) {
	// The clock starts before the deadline is set: started the other way
	// round, a check that timed out read shorter than its own timeout by
	// whatever ran in between (2.4 ms on a loaded CI runner under -race).
	started := time.Now()
	result = Result{CheckID: check.ID}
	defer func() { result.DurationMS = float64(time.Since(started).Microseconds()) / 1000 }()

	timeout := time.Duration(check.TimeoutMS) * time.Millisecond
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	method := check.Method
	if method == "" {
		method = http.MethodGet
	}

	req, err := http.NewRequestWithContext(ctx, method, check.URL, nil)
	if err != nil {
		result.Error = err.Error()
		return result
	}
	req.Header.Set("User-Agent", "SIRIUS-synthetic/1")
	resp, err := p.client.Do(req)
	if err != nil {
		result.Error = describe(err)
		// An expired certificate refuses the connection, and that is the run
		// whose date matters most.
		var refused *tls.CertificateVerificationError
		if errors.As(err, &refused) {
			result.CertExpiresAt = leafExpiry(refused.UnverifiedCertificates)
		}
		return result
	}
	defer resp.Body.Close()
	if resp.TLS != nil {
		result.CertExpiresAt = leafExpiry(resp.TLS.PeerCertificates)
	}
	result.Status = resp.StatusCode

	switch {
	case check.ExpectStatus != 0 && resp.StatusCode != check.ExpectStatus:
		result.Error = fmt.Sprintf("status %d, expected %d", resp.StatusCode, check.ExpectStatus)
		return result
	case check.ExpectStatus == 0 && resp.StatusCode >= 400:
		result.Error = fmt.Sprintf("status %d", resp.StatusCode)
		return result
	}
	if check.Contains != "" {
		body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
		if err != nil {
			result.Error = describe(err)
			return result
		}
		if !strings.Contains(string(body), check.Contains) {
			result.Error = fmt.Sprintf("body does not contain %q", check.Contains)
			return result
		}
	}
	result.OK = true
	return result
}

// leafExpiry reads the server's own certificate only: a chain often carries an
// old cross-signed root that expired and that no client checks.
func leafExpiry(chain []*x509.Certificate) *time.Time {
	if len(chain) == 0 {
		return nil
	}
	expires := chain[0].NotAfter.UTC()
	return &expires
}

// describe names a transport failure the way an operator would search for it.
func describe(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "connection refused"
	default:
		return err.Error()
	}
}

// Store is where checks come from and results go.
type Store interface {
	EnabledChecks(ctx context.Context) ([]Check, error)
	// LastRuns is when each check last ran, so the schedule survives a
	// restart and two replicas taking turns.
	LastRuns(ctx context.Context) (map[int64]time.Time, error)
	RecordResult(ctx context.Context, r Result) error
	TrimResults(ctx context.Context, before time.Time) error
}

// Probe is what runs a check; the Prober in production, a stub in a test.
type Probe interface {
	Probe(ctx context.Context, check Check) Result
}

// Lock is the guarantee that one replica probes: two would double every
// result and every request to the checked service.
type Lock interface {
	Acquire(ctx context.Context) (bool, error)
	Release(ctx context.Context) error
}

type Options struct {
	Store  Store
	Prober Probe
	Lock   Lock
	Logger *slog.Logger
	// Observe is told how each tick went, for the system health page.
	Observe func(started time.Time, held bool, err error)
	// Tick is how often the schedule is looked at; a check's own interval
	// decides whether it runs.
	Tick time.Duration
	Now  func() time.Time
}

// Runner runs due checks on every tick.
type Runner struct{ opts Options }

// concurrency bounds the checks in flight, so a list of slow URLs cannot pile
// up goroutines faster than they time out.
const concurrency = 8

func NewRunner(opts Options) *Runner {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Tick <= 0 {
		opts.Tick = 10 * time.Second
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &Runner{opts: opts}
}

// Run loops until ctx ends.
func (r *Runner) Run(ctx context.Context) {
	ticker := time.NewTicker(r.opts.Tick)
	defer ticker.Stop()
	defer func() {
		if r.opts.Lock != nil {
			_ = r.opts.Lock.Release(context.Background())
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			started := time.Now()
			if r.opts.Lock != nil {
				if held, err := r.opts.Lock.Acquire(ctx); err != nil || !held {
					r.observe(started, false, nil)
					continue
				}
			}
			r.observe(started, true, r.Tick(ctx))
		}
	}
}

func (r *Runner) observe(started time.Time, held bool, err error) {
	if r.opts.Observe != nil {
		r.opts.Observe(started, held, err)
	}
}

// Tick runs every check that is due and trims results past retention.
func (r *Runner) Tick(ctx context.Context) error {
	now := r.opts.Now().UTC()
	checks, err := r.opts.Store.EnabledChecks(ctx)
	if err != nil {
		return err
	}
	last, err := r.opts.Store.LastRuns(ctx)
	if err != nil {
		return err
	}

	slots := make(chan struct{}, concurrency)
	var wg sync.WaitGroup
	for _, check := range checks {
		if !Due(check, last[check.ID], now) {
			continue
		}
		wg.Add(1)
		slots <- struct{}{}
		go func(check Check) {
			defer wg.Done()
			defer func() { <-slots }()
			result := r.opts.Prober.Probe(ctx, check)
			// Stamped with the tick, not the finish: the schedule is computed
			// from it, and a slow check must not drift its own interval.
			result.At = now
			if err := r.opts.Store.RecordResult(ctx, result); err != nil {
				r.opts.Logger.Warn("synthetic result was not stored", "check", check.Name, "error", err)
			}
		}(check)
	}
	wg.Wait()

	if err := r.opts.Store.TrimResults(ctx, now.Add(-DefaultRetention)); err != nil {
		r.opts.Logger.Warn("old synthetic results were not trimmed", "error", err)
	}
	return nil
}
