package alerting_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/alerting"
	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/notify"
)

// --- fakes -------------------------------------------------------------------

type fakeStore struct {
	mu       sync.Mutex
	rules    []alerting.Rule
	states   map[string]alerting.State
	silences []alerting.Silence
	onCall   []string
	saved    []alerting.State
	snapshot []byte
}

func newFakeStore(rules ...alerting.Rule) *fakeStore {
	return &fakeStore{rules: rules, states: map[string]alerting.State{}}
}

func (f *fakeStore) EnabledRules(context.Context) ([]alerting.Rule, error) { return f.rules, nil }

func (f *fakeStore) AlertStates(context.Context) (map[string]alerting.State, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make(map[string]alerting.State, len(f.states))
	for key, value := range f.states {
		out[key] = value
	}
	return out, nil
}

func (f *fakeStore) SaveAlertState(_ context.Context, s alerting.State, snapshot []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.states[s.Fingerprint] = s
	f.saved = append(f.saved, s)
	if len(snapshot) > 0 {
		f.snapshot = snapshot
	}
	return nil
}

func (f *fakeStore) ActiveSilences(context.Context, time.Time) ([]alerting.Silence, error) {
	return f.silences, nil
}

func (f *fakeStore) OnCallAt(context.Context, time.Time) ([]string, error) { return f.onCall, nil }

func (f *fakeStore) AcknowledgeAlert(_ context.Context, fingerprint, by string, at time.Time) (alerting.State, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	state := f.states[fingerprint].Acknowledge(by, at)
	f.states[fingerprint] = state
	return state, nil
}

func (f *fakeStore) CreateSilence(_ context.Context, s alerting.Silence, _ int64) (alerting.Silence, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s.ID = int64(len(f.silences) + 1)
	f.silences = append(f.silences, s)
	return s, nil
}

type fakeSeries struct {
	services []model.ServiceSummary
	series   model.REDSeries
	err      error
}

func (f *fakeSeries) Services(context.Context, model.ServiceFilter) ([]model.ServiceSummary, error) {
	return f.services, f.err
}

func (f *fakeSeries) RED(context.Context, model.REDFilter) (model.REDSeries, error) {
	return f.series, f.err
}

type fakeChannels struct{ channels []notify.Channel }

func (f *fakeChannels) Channels(context.Context) ([]notify.Channel, error) { return f.channels, nil }

type capturingSender struct {
	mu       sync.Mutex
	kind     string
	messages []notify.Message
}

func (c *capturingSender) Kind() string { return c.kind }

func (c *capturingSender) Send(_ context.Context, _ notify.Channel, message notify.Message) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.messages = append(c.messages, message)
	return nil
}

func (c *capturingSender) all() []notify.Message {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]notify.Message(nil), c.messages...)
}

type fakeLock struct {
	held bool
	err  error
}

func (f *fakeLock) Acquire(context.Context) (bool, error) { return f.held, f.err }
func (f *fakeLock) Release(context.Context) error         { return nil }

type stubAnalyzer struct{ narrative string }

func (s stubAnalyzer) Analyze(context.Context, model.RCARequest) (model.RCAResult, error) {
	return model.RCAResult{Narrative: s.narrative, ChangePoint: &model.ChangePoint{Direction: 1},
		Causes: []model.RCACause{{Service: "payment-api", Kind: model.CauseService, Score: 0.9,
			MetricLabel: model.MetricKind(alerting.MetricLatencyP99),
			Evidence:    model.RCAEvidence{Before: 100e6, After: 900e6, Delta: 800e6}}}}, nil
}

// --- harness -----------------------------------------------------------------

type harness struct {
	runner   *alerting.Runner
	store    *fakeStore
	series   *fakeSeries
	sender   *capturingSender
	clock    *time.Time
	channels *fakeChannels
}

func newHarness(t *testing.T, rules []alerting.Rule, opts func(*alerting.RunnerOptions)) *harness {
	t.Helper()

	now := time.Date(2026, 9, 3, 12, 0, 0, 0, time.UTC)
	store := newFakeStore(rules...)
	series := &fakeSeries{}
	sender := &capturingSender{kind: "telegram"}
	channels := &fakeChannels{channels: []notify.Channel{
		{ID: 1, Name: "ops", Kind: "telegram", Enabled: true},
	}}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	options := alerting.RunnerOptions{
		Store: store, Writer: store, Series: series, Channels: channels,
		Dispatch: notify.NewDispatcher(notify.DispatcherOptions{
			Senders: []notify.Sender{sender}, Logger: logger, Sleep: func(time.Duration) {},
		}),
		Logger:     logger,
		ConsoleURL: func(context.Context) string { return "https://helios.example" },
		Now:        func() time.Time { return now },
	}
	if opts != nil {
		opts(&options)
	}
	return &harness{
		runner: alerting.NewRunner(options), store: store, series: series,
		sender: sender, clock: &now, channels: channels,
	}
}

func serviceAt(name string, p99 time.Duration, calls uint64, lastSeen time.Time) model.ServiceSummary {
	return model.ServiceSummary{
		Name: name, LastSeen: lastSeen,
		RED: model.RED{Calls: calls, Latency: model.Quantiles{P99: uint64(p99)}},
	}
}

func latencyRule() alerting.Rule {
	return alerting.Rule{
		ID: 1, Name: "checkout p99", Kind: alerting.KindThreshold, Service: "checkout",
		Environment: "production", Severity: alerting.SeverityCritical, Enabled: true,
		ChannelIDs: []int64{1},
		Definition: alerting.Definition{
			Metric: alerting.MetricLatencyP99, Comparator: alerting.Above,
			Threshold: float64(500 * time.Millisecond),
		},
	}
}

// --- tests -------------------------------------------------------------------

func TestRunnerDeliversOneMessagePerFiringAlert(t *testing.T) {
	h := newHarness(t, []alerting.Rule{latencyRule()}, func(o *alerting.RunnerOptions) {
		o.RCA = stubAnalyzer{narrative: "payment-api slowed first"}
	})
	h.series.services = []model.ServiceSummary{serviceAt("checkout", 900*time.Millisecond, 100, *h.clock)}

	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}

	messages := h.sender.all()
	if len(messages) != 1 {
		t.Fatalf("%d messages, want one", len(messages))
	}
	message := messages[0]
	if message.Title == "" || message.Body == "" {
		t.Fatalf("message = %+v", message)
	}
	// The RCA answer belongs in the message: it is the difference between a
	// page that starts an investigation and one that finishes it.
	if want := "payment-api slowed down too, it was 100 ms, now 900 ms"; !strings.Contains(message.Body, want) {
		t.Errorf("body = %q, want the likely cause in it", message.Body)
	}
	if len(message.Buttons) < 2 {
		t.Errorf("buttons = %+v, want acknowledge, silence and open", message.Buttons)
	}
	if h.store.snapshot == nil {
		t.Error("no RCA snapshot was frozen at the moment it fired")
	}

	// A second tick with the same condition delivers nothing more.
	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("second Tick: %v", err)
	}
	if got := len(h.sender.all()); got != 1 {
		t.Errorf("%d messages after a second identical tick, want the first one only", got)
	}
}

func TestRunnerDeliversResolution(t *testing.T) {
	h := newHarness(t, []alerting.Rule{latencyRule()}, nil)
	h.series.services = []model.ServiceSummary{serviceAt("checkout", 900*time.Millisecond, 100, *h.clock)}
	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}

	h.series.services = []model.ServiceSummary{serviceAt("checkout", 90*time.Millisecond, 100, *h.clock)}
	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}

	messages := h.sender.all()
	if len(messages) != 2 {
		t.Fatalf("%d messages, want the firing and the recovery", len(messages))
	}
	if !strings.HasPrefix(messages[1].Title, "✅") {
		t.Errorf("second message = %q, want it to say it recovered", messages[1].Title)
	}
	if len(messages[1].Buttons) > 1 {
		t.Error("a resolved alert offers acknowledge and silence buttons that do nothing")
	}
}

func TestRunnerSuppressesASilencedAlertButStillStoresIt(t *testing.T) {
	h := newHarness(t, []alerting.Rule{latencyRule()}, nil)
	h.store.silences = []alerting.Silence{{
		ID: 1, Service: "checkout", Reason: "migrating the database", Author: "ikhtiyor",
		StartsAt: h.clock.Add(-time.Hour), EndsAt: h.clock.Add(time.Hour),
	}}
	h.series.services = []model.ServiceSummary{serviceAt("checkout", 900*time.Millisecond, 100, *h.clock)}

	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if got := len(h.sender.all()); got != 0 {
		t.Errorf("%d messages, want none: the alert is silenced", got)
	}
	// Stored anyway, so the console shows it firing and somebody can see what
	// the silence is hiding.
	if len(h.store.saved) == 0 || h.store.saved[0].Phase != alerting.PhaseFiring {
		t.Errorf("saved = %+v, want the alert recorded as firing", h.store.saved)
	}
}

func TestRunnerHoldsARuleDuringMaintenanceAndFiresAfterIt(t *testing.T) {
	h := newHarness(t, []alerting.Rule{latencyRule()}, nil)
	h.store.silences = []alerting.Silence{{
		ID: 1, Service: "checkout", Reason: "lab stopped on purpose", Author: "ikhtiyor", Maintenance: true,
		StartsAt: h.clock.Add(-time.Hour), EndsAt: h.clock.Add(time.Minute),
	}}
	h.series.services = []model.ServiceSummary{serviceAt("checkout", 900*time.Millisecond, 100, *h.clock)}

	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	// Not even stored: a stored firing state is what opens an incident, and a
	// planned outage is not one.
	if got := len(h.sender.all()); got != 0 || len(h.store.saved) != 0 {
		t.Fatalf("messages %d, saved %+v during maintenance, want neither", got, h.store.saved)
	}

	// Still broken once the window is over: that is an outage, told as usual.
	*h.clock = h.clock.Add(2 * time.Minute)
	h.series.services = []model.ServiceSummary{serviceAt("checkout", 900*time.Millisecond, 100, *h.clock)}
	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if got := len(h.sender.all()); got != 1 {
		t.Errorf("%d messages after the window, want the alert", got)
	}
}

func TestRunnerGroupsAlertsThatBrokeTogether(t *testing.T) {
	first := latencyRule()
	first.Definition.GroupBy = []string{"environment"}
	second := latencyRule()
	second.ID, second.Name, second.Service = 2, "cart p99", "cart"
	second.Definition.GroupBy = []string{"environment"}

	h := newHarness(t, []alerting.Rule{first, second}, nil)
	h.series.services = []model.ServiceSummary{
		serviceAt("checkout", 900*time.Millisecond, 100, *h.clock),
		serviceAt("cart", 900*time.Millisecond, 100, *h.clock),
	}

	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	messages := h.sender.all()
	if len(messages) != 1 {
		t.Fatalf("%d messages, want one: a deploy that breaks two services is one incident", len(messages))
	}
	if !strings.Contains(messages[0].Body, "checkout") || !strings.Contains(messages[0].Body, "cart") {
		t.Errorf("body = %q, want both services in it", messages[0].Body)
	}
	// A group has nothing single to acknowledge, so it links rather than
	// offering a button that would take six alerts with one tap.
	for _, button := range messages[0].Buttons {
		if button.Action == notify.ActionAck {
			t.Error("a multi-alert group offered an acknowledge button")
		}
	}
}

func TestRunnerDoesNotEvaluateWithoutTheLock(t *testing.T) {
	h := newHarness(t, []alerting.Rule{latencyRule()}, func(o *alerting.RunnerOptions) {
		o.Lock = &fakeLock{held: false}
	})
	h.series.services = []model.ServiceSummary{serviceAt("checkout", 900*time.Millisecond, 100, *h.clock)}

	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if len(h.store.saved) != 0 || len(h.sender.all()) != 0 {
		t.Error("evaluated while another process held the lock: two replicas would both page")
	}
}

func TestRunnerReportsALockItCannotTake(t *testing.T) {
	h := newHarness(t, []alerting.Rule{latencyRule()}, func(o *alerting.RunnerOptions) {
		o.Lock = &fakeLock{err: errors.New("connection lost")}
	})
	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("Tick returned %v; a lock failure is a log line, not a dead loop", err)
	}
	if len(h.store.saved) != 0 {
		t.Error("evaluated without knowing whether it holds the lock")
	}
}

func TestRunnerWarnsRatherThanCrashingWhenARuleHasNoChannel(t *testing.T) {
	rule := latencyRule()
	rule.ChannelIDs = nil

	h := newHarness(t, []alerting.Rule{rule}, nil)
	h.series.services = []model.ServiceSummary{serviceAt("checkout", 900*time.Millisecond, 100, *h.clock)}

	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if len(h.store.saved) == 0 {
		t.Error("the alert was not stored, so the console would not show it firing either")
	}
}

func TestHeartbeatFiresForAServiceThatStopped(t *testing.T) {
	rule := alerting.Rule{
		ID: 5, Name: "checkout is alive", Kind: alerting.KindHeartbeat, Service: "checkout",
		Severity: alerting.SeverityCritical, Enabled: true, ChannelIDs: []int64{1},
		Definition: alerting.Definition{StaleAfterSeconds: 300},
	}
	h := newHarness(t, []alerting.Rule{rule}, nil)
	h.series.services = []model.ServiceSummary{
		serviceAt("checkout", 10*time.Millisecond, 5, h.clock.Add(-30*time.Minute)),
	}

	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	messages := h.sender.all()
	if len(messages) != 1 {
		t.Fatalf("%d messages, want one for the silent service", len(messages))
	}
	if text := messages[0].Title + messages[0].Body; !strings.Contains(text, "sends no data") || !strings.Contains(text, "30m ago") {
		t.Errorf("text = %q, want it to say the service went quiet, and for how long", text)
	}
}

func TestAcknowledgeFromAButtonRecordsWhoTapped(t *testing.T) {
	h := newHarness(t, []alerting.Rule{latencyRule()}, nil)
	h.series.services = []model.ServiceSummary{serviceAt("checkout", 900*time.Millisecond, 100, *h.clock)}
	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}

	fingerprint := h.store.saved[0].Fingerprint
	if err := h.runner.Acknowledge(context.Background(), fingerprint, "telegram:ikhtiyor"); err != nil {
		t.Fatalf("Acknowledge: %v", err)
	}

	states, _ := h.store.AlertStates(context.Background())
	state := states[fingerprint]
	if state.AcknowledgedAt == nil || state.AcknowledgedBy != "telegram:ikhtiyor" {
		t.Fatalf("state = %+v, want the tap recorded against the Telegram identity", state)
	}
}

func TestSilenceFromAButtonCoversOnlyThatAlert(t *testing.T) {
	h := newHarness(t, []alerting.Rule{latencyRule()}, nil)
	h.series.services = []model.ServiceSummary{serviceAt("checkout", 900*time.Millisecond, 100, *h.clock)}
	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}

	fingerprint := h.store.saved[0].Fingerprint
	if err := h.runner.Silence(context.Background(), fingerprint, "telegram:ikhtiyor", time.Hour); err != nil {
		t.Fatalf("Silence: %v", err)
	}

	if len(h.store.silences) != 1 {
		t.Fatalf("%d silences, want one", len(h.store.silences))
	}
	silence := h.store.silences[0]
	if silence.Service != "checkout" || silence.RuleID != 1 {
		t.Errorf("silence = %+v; a button on a phone must not silence the instance", silence)
	}
	if silence.Author != "telegram:ikhtiyor" || silence.Reason == "" {
		t.Errorf("silence = %+v, want it to say who and why", silence)
	}
}

// fakeSightings is the control plane's record of when telemetry last arrived,
// which is not bounded by the evaluator's window the way the span store is.
type fakeSightings struct{ entries []model.ServiceRegistryEntry }

func (f *fakeSightings) Registry(context.Context, string) ([]model.ServiceRegistryEntry, error) {
	return f.entries, nil
}

func heartbeatRule(stale time.Duration) alerting.Rule {
	return alerting.Rule{
		ID: 9, Name: "No telemetry", Kind: alerting.KindHeartbeat, Service: "checkout",
		Environment: "production", Severity: alerting.SeverityWarning, Enabled: true,
		ChannelIDs: []int64{1},
		Definition: alerting.Definition{StaleAfterSeconds: int(stale.Seconds())},
	}
}

// The failure a heartbeat exists to catch is a service that goes quiet for
// longer than the evaluator's window. Read from the span store alone, such a
// service disappears from the rollup entirely and its last sighting reads as
// zero — "never reported" — so the rule stays quiet through exactly the outage
// it was written for. The registry is where the answer actually lives.
func TestHeartbeatFiresForAServiceGoneFromTheWindow(t *testing.T) {
	h := newHarness(t, []alerting.Rule{heartbeatRule(10 * time.Minute)}, func(o *alerting.RunnerOptions) {
		o.Sightings = &fakeSightings{entries: []model.ServiceRegistryEntry{{
			Service:     "checkout",
			Environment: "production",
			LastSeenAt:  time.Date(2026, 9, 3, 11, 45, 0, 0, time.UTC),
		}}}
	})
	// Nothing in the rollup: fifteen minutes of silence is three windows.
	h.series.services = nil

	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("evaluate: %v", err)
	}

	states := h.store.saved
	if len(states) != 1 {
		t.Fatalf("want one alert state, got %d", len(states))
	}
	if states[0].Phase != alerting.PhaseFiring {
		t.Fatalf("phase = %q, want firing: %s", states[0].Phase, states[0].Summary)
	}
	if !strings.Contains(states[0].Summary, "15m") {
		t.Errorf("summary = %q, want the silence in it", states[0].Summary)
	}
}

// A retired service is silent because somebody decided it should be. Its
// heartbeat kept firing anyway: seven retired practice services were each
// paging "No telemetry" weeks after they were retired.
func TestHeartbeatStaysQuietForARetiredService(t *testing.T) {
	retired := time.Date(2026, 9, 3, 11, 50, 0, 0, time.UTC)
	h := newHarness(t, []alerting.Rule{heartbeatRule(10 * time.Minute)}, func(o *alerting.RunnerOptions) {
		o.Sightings = &fakeSightings{entries: []model.ServiceRegistryEntry{{
			Service:     "checkout",
			Environment: "production",
			LastSeenAt:  time.Date(2026, 9, 3, 11, 45, 0, 0, time.UTC),
			RetiredAt:   &retired,
		}}}
	})
	h.series.services = nil

	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	for _, state := range h.store.saved {
		if state.Phase == alerting.PhaseFiring {
			t.Fatalf("fired for a retired service: %s", state.Summary)
		}
	}
}

// A rule naming a service the registry has never heard of is a typo in the
// rule, not an outage. It must stay quiet.
func TestHeartbeatStaysQuietForAServiceNobodyHasEverSeen(t *testing.T) {
	h := newHarness(t, []alerting.Rule{heartbeatRule(10 * time.Minute)}, func(o *alerting.RunnerOptions) {
		o.Sightings = &fakeSightings{entries: nil}
	})
	h.series.services = nil

	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	for _, state := range h.store.saved {
		if state.Phase == alerting.PhaseFiring {
			t.Fatalf("fired for a service that never reported: %s", state.Summary)
		}
	}
}

type stubErrors struct {
	classes []model.ErrorClass
	asked   []model.ErrorFilter
}

func (s *stubErrors) Errors(_ context.Context, f model.ErrorFilter) ([]model.ErrorClass, error) {
	s.asked = append(s.asked, f)
	return s.classes, nil
}

func TestRunnerNamesTheMostFrequentErrorOfAnErrorRateAlert(t *testing.T) {
	rule := latencyRule()
	rule.Definition = alerting.Definition{Metric: alerting.MetricErrorRate, Comparator: alerting.Above, Threshold: 0.05}
	errs := &stubErrors{classes: []model.ErrorClass{
		{Operation: "GET /rare", Type: "Timeout", Occurrences: 3},
		{Operation: "POST /pay", Type: "HTTP 500", Occurrences: 40},
	}}
	h := newHarness(t, []alerting.Rule{rule}, func(o *alerting.RunnerOptions) { o.Errors = errs })
	svc := serviceAt("checkout", time.Millisecond, 100, *h.clock)
	svc.RED.Errors, svc.RED.ErrorRate = 50, 0.5
	h.series.services = []model.ServiceSummary{svc}

	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	messages := h.sender.all()
	if len(messages) != 1 {
		t.Fatalf("%d messages, want one", len(messages))
	}
	if want := "Most frequent error: `POST /pay`, 40 times"; !strings.Contains(messages[0].Body, want) {
		t.Errorf("body = %q, want %q", messages[0].Body, want)
	}
	if len(errs.asked) != 1 || errs.asked[0].Service != "checkout" || errs.asked[0].Environment != "production" {
		t.Errorf("asked = %+v, want one read scoped to checkout/production", errs.asked)
	}
}

func TestRunnerDoesNotReadErrorsForALatencyAlert(t *testing.T) {
	errs := &stubErrors{}
	h := newHarness(t, []alerting.Rule{latencyRule()}, func(o *alerting.RunnerOptions) { o.Errors = errs })
	h.series.services = []model.ServiceSummary{serviceAt("checkout", 900*time.Millisecond, 100, *h.clock)}

	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if len(errs.asked) != 0 {
		t.Errorf("a latency alert read the error list %d times", len(errs.asked))
	}
}

func TestRunnerRemindsOfAnAlertNobodyTook(t *testing.T) {
	rule := latencyRule()
	rule.RepeatEvery = time.Hour
	h := newHarness(t, []alerting.Rule{rule}, nil)
	h.series.services = []model.ServiceSummary{serviceAt("checkout", 900*time.Millisecond, 100, *h.clock)}
	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}

	*h.clock = h.clock.Add(time.Hour)
	h.series.services = []model.ServiceSummary{serviceAt("checkout", 900*time.Millisecond, 100, *h.clock)}
	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}

	messages := h.sender.all()
	if len(messages) != 2 {
		t.Fatalf("%d messages, want the firing and one reminder", len(messages))
	}
	if !strings.Contains(messages[1].Body, "Nobody has taken this yet.") {
		t.Errorf("reminder = %q", messages[1].Body)
	}
}
