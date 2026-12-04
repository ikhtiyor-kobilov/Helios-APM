package api_test

import (
	"context"
	"sync"
	"time"

	"github.com/helios-io/helios/internal/alerting"
	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/notify"
)

// memoryAlerts is an in-memory api.Alerts. The endpoints are HTTP logic and
// scoping; exercising them against PostgreSQL would test pgx.
type memoryAlerts struct {
	mu        sync.Mutex
	rules     map[int64]alerting.Rule
	states    map[string]alerting.State
	snapshots map[string][]byte
	silences  map[int64]alerting.Silence
	channels  map[int64]notify.Channel
	policies  map[int64]alerting.Policy
	nextID    int64
}

func newMemoryAlerts() *memoryAlerts {
	return &memoryAlerts{
		rules: map[int64]alerting.Rule{}, states: map[string]alerting.State{},
		snapshots: map[string][]byte{}, silences: map[int64]alerting.Silence{},
		channels: map[int64]notify.Channel{}, policies: map[int64]alerting.Policy{}, nextID: 1,
	}
}

func (m *memoryAlerts) id() int64 { id := m.nextID; m.nextID++; return id }

func (m *memoryAlerts) Rules(context.Context) ([]alerting.Rule, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]alerting.Rule, 0, len(m.rules))
	for _, rule := range m.rules {
		out = append(out, rule)
	}
	return out, nil
}

func (m *memoryAlerts) SaveRule(_ context.Context, rule alerting.Rule) (alerting.Rule, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if rule.ID == 0 {
		rule.ID = m.id()
	} else if old, ok := m.rules[rule.ID]; !ok {
		return alerting.Rule{}, model.ErrNotFound
	} else {
		// Like the PostgreSQL store, an update never rewrites who wrote it.
		rule.Origin = old.Origin
	}
	m.rules[rule.ID] = rule
	return rule, nil
}

func (m *memoryAlerts) DeleteRule(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.rules[id]; !ok {
		return model.ErrNotFound
	}
	delete(m.rules, id)
	return nil
}

func (m *memoryAlerts) Alerts(_ context.Context, includeResolved bool, _ int) ([]alerting.State, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]alerting.State, 0, len(m.states))
	for _, state := range m.states {
		if !includeResolved && state.Phase != alerting.PhaseFiring {
			continue
		}
		out = append(out, state)
	}
	return out, nil
}

func (m *memoryAlerts) AlertState(_ context.Context, fingerprint string) (alerting.State, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	state, ok := m.states[fingerprint]
	if !ok {
		return alerting.State{}, model.ErrNotFound
	}
	return state, nil
}

func (m *memoryAlerts) AlertSnapshot(_ context.Context, fingerprint string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.states[fingerprint]; !ok {
		return nil, model.ErrNotFound
	}
	return m.snapshots[fingerprint], nil
}

func (m *memoryAlerts) AcknowledgeAlert(_ context.Context, fingerprint, by string, at time.Time) (alerting.State, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	state, ok := m.states[fingerprint]
	if !ok {
		return alerting.State{}, model.ErrNotFound
	}
	state = state.Acknowledge(by, at)
	m.states[fingerprint] = state
	return state, nil
}

func (m *memoryAlerts) Silences(context.Context) ([]alerting.Silence, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]alerting.Silence, 0, len(m.silences))
	for _, silence := range m.silences {
		out = append(out, silence)
	}
	return out, nil
}

func (m *memoryAlerts) CreateSilence(_ context.Context, s alerting.Silence, _ int64) (alerting.Silence, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s.ID = m.id()
	m.silences[s.ID] = s
	return s, nil
}

func (m *memoryAlerts) DeleteSilence(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.silences[id]; !ok {
		return model.ErrNotFound
	}
	delete(m.silences, id)
	return nil
}

func (m *memoryAlerts) Channels(context.Context) ([]notify.Channel, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]notify.Channel, 0, len(m.channels))
	for _, channel := range m.channels {
		out = append(out, channel)
	}
	return out, nil
}

func (m *memoryAlerts) Channel(_ context.Context, id int64) (notify.Channel, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	channel, ok := m.channels[id]
	if !ok {
		return notify.Channel{}, model.ErrNotFound
	}
	return channel, nil
}

func (m *memoryAlerts) SaveChannel(_ context.Context, channel notify.Channel) (notify.Channel, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if channel.ID == 0 {
		channel.ID = m.id()
		channel.CreatedAt = time.Now().UTC()
	}
	m.channels[channel.ID] = channel
	return channel, nil
}

func (m *memoryAlerts) DeleteChannel(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.channels[id]; !ok {
		return model.ErrNotFound
	}
	delete(m.channels, id)
	return nil
}

func (m *memoryAlerts) Policies(context.Context) ([]alerting.Policy, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]alerting.Policy, 0, len(m.policies))
	for _, policy := range m.policies {
		out = append(out, policy)
	}
	return out, nil
}

func (m *memoryAlerts) SavePolicy(_ context.Context, policy alerting.Policy) (alerting.Policy, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if policy.ID == 0 {
		policy.ID = m.id()
	} else if _, ok := m.policies[policy.ID]; !ok {
		return alerting.Policy{}, model.ErrNotFound
	}
	m.policies[policy.ID] = policy
	return policy, nil
}

func (m *memoryAlerts) DeletePolicy(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.policies[id]; !ok {
		return model.ErrNotFound
	}
	delete(m.policies, id)
	return nil
}

func (m *memoryAlerts) Deliveries(context.Context, int) ([]notify.Delivery, error) {
	return []notify.Delivery{}, nil
}

// seedAlert puts a firing alert and its rule in place.
func (m *memoryAlerts) seedAlert(service string, rule alerting.Rule) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if rule.ID == 0 {
		rule.ID = m.id()
	}
	m.rules[rule.ID] = rule

	fingerprint := alerting.Fingerprint(rule.ID, service, "production", "")
	m.states[fingerprint] = alerting.State{
		Fingerprint: fingerprint, RuleID: rule.ID, Service: service, Environment: "production",
		Phase: alerting.PhaseFiring, Summary: "p99 is 900ms", Since: time.Now().UTC(),
	}
	m.snapshots[fingerprint] = []byte(`{"narrative":"payment-api slowed first"}`)
	return fingerprint
}

// recordingNotifier stands in for the dispatcher on the channel test endpoint.
type recordingNotifier struct {
	mu       sync.Mutex
	messages []notify.Message
	err      error
}

func (r *recordingNotifier) Dispatch(_ context.Context, channels []notify.Channel, message notify.Message, _, _ string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return r.err
	}
	for range channels {
		r.messages = append(r.messages, message)
	}
	return nil
}

func (r *recordingNotifier) all() []notify.Message {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]notify.Message(nil), r.messages...)
}
