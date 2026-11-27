package opamp

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/open-telemetry/opamp-go/protobufs"
	"google.golang.org/protobuf/proto"

	"github.com/helios-io/helios/internal/model"
)

type memoryStore struct {
	agents map[string]model.Agent
	fail   error
}

func (m *memoryStore) Agent(_ context.Context, uid string) (model.Agent, error) {
	if m.fail != nil {
		return model.Agent{}, m.fail
	}
	agent, ok := m.agents[uid]
	if !ok {
		return model.Agent{}, model.ErrNotFound
	}
	return agent, nil
}

func (m *memoryStore) SaveAgent(_ context.Context, agent model.Agent) error {
	m.agents[agent.InstanceUID] = agent
	return nil
}

var uid = []byte{0x01, 0x93, 0x5f, 0x2a, 0, 0, 0x70, 0, 0x80, 0, 0, 0, 0, 0, 0, 0x2a}

func str(key, value string) *protobufs.KeyValue {
	return &protobufs.KeyValue{Key: key, Value: &protobufs.AnyValue{Value: &protobufs.AnyValue_StringValue{StringValue: value}}}
}

// What a collector-contrib opamp extension sends first: everything.
func fullReport(seq uint64) *protobufs.AgentToServer {
	return &protobufs.AgentToServer{
		InstanceUid: uid,
		SequenceNum: seq,
		AgentDescription: &protobufs.AgentDescription{
			IdentifyingAttributes:    []*protobufs.KeyValue{str("service.name", "otelcol-contrib"), str("service.version", "0.120.0")},
			NonIdentifyingAttributes: []*protobufs.KeyValue{str("host.name", "swarm-2"), str("os.type", "linux")},
		},
		Capabilities: uint64(protobufs.AgentCapabilities_AgentCapabilities_ReportsStatus |
			protobufs.AgentCapabilities_AgentCapabilities_ReportsEffectiveConfig |
			protobufs.AgentCapabilities_AgentCapabilities_ReportsHealth),
		Health: &protobufs.ComponentHealth{
			Healthy: true, StartTimeUnixNano: uint64(time.Date(2026, 11, 27, 3, 0, 0, 0, time.UTC).UnixNano()), Status: "StatusOK",
			ComponentHealthMap: map[string]*protobufs.ComponentHealth{
				"pipeline:metrics": {Healthy: true, Status: "StatusOK", ComponentHealthMap: map[string]*protobufs.ComponentHealth{
					"exporter:otlphttp": {Healthy: false, Status: "StatusRecoverableError", LastError: "503 Service Unavailable"},
				}},
			},
		},
		EffectiveConfig: &protobufs.EffectiveConfig{ConfigMap: &protobufs.AgentConfigMap{ConfigMap: map[string]*protobufs.AgentConfigObject{
			"": {ContentType: "text/yaml", Body: []byte("exporters:\n  otlphttp:\n    headers:\n      Authorization: Bearer hlsk_abcd1234_" + strings.Repeat("x", 43) + "\n")},
		}}},
	}
}

func post(t *testing.T, h http.Handler, msg *protobufs.AgentToServer, gz bool) (*httptest.ResponseRecorder, *protobufs.ServerToAgent) {
	t.Helper()
	body, err := proto.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, Path, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/x-protobuf")
	if gz {
		var buf bytes.Buffer
		w := gzip.NewWriter(&buf)
		_, _ = w.Write(body)
		_ = w.Close()
		req = httptest.NewRequest(http.MethodPost, Path, &buf)
		req.Header.Set("Content-Encoding", "gzip")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var reply protobufs.ServerToAgent
	if rec.Code == http.StatusOK {
		if err := proto.Unmarshal(rec.Body.Bytes(), &reply); err != nil {
			t.Fatalf("reply is not a ServerToAgent: %v", err)
		}
	}
	return rec, &reply
}

func newHandler(store *memoryStore) *Handler {
	h := NewHandler(store, nil)
	h.now = func() time.Time { return time.Date(2026, 11, 27, 4, 0, 0, 0, time.UTC) }
	return h
}

func TestAFirstReportIsKeptAsTheAgentSentIt(t *testing.T) {
	store := &memoryStore{agents: map[string]model.Agent{}}
	rec, reply := post(t, newHandler(store), fullReport(0), true)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	if reply.GetFlags()&uint64(protobufs.ServerToAgentFlags_ServerToAgentFlags_ReportFullState) != 0 {
		t.Error("asked for the full state of an agent that has just sent it")
	}
	if reply.GetCapabilities()&uint64(protobufs.ServerCapabilities_ServerCapabilities_OffersRemoteConfig) != 0 {
		t.Error("offered remote configuration, which this server never sends")
	}

	agent := store.agents[hex.EncodeToString(uid)]
	if agent.Identifying["service.version"] != "0.120.0" || agent.NonIdentifying["host.name"] != "swarm-2" {
		t.Errorf("description = %v / %v", agent.Identifying, agent.NonIdentifying)
	}
	if agent.Healthy == nil || !*agent.Healthy {
		t.Errorf("healthy = %v, want true", agent.Healthy)
	}
	exporter := agent.Components["pipeline:metrics/exporter:otlphttp"]
	if exporter.Healthy || exporter.LastError != "503 Service Unavailable" {
		t.Errorf("nested component = %+v, want its own failure kept", exporter)
	}
	if strings.Contains(agent.EffectiveConfig, "hlsk_") || !strings.Contains(agent.EffectiveConfig, "Authorization: [REDACTED]") {
		t.Errorf("the key reached the store:\n%s", agent.EffectiveConfig)
	}
	want := []string{"reports_status", "reports_effective_config", "reports_health"}
	if strings.Join(agent.Capabilities, ",") != strings.Join(want, ",") {
		t.Errorf("capabilities = %v, want %v", agent.Capabilities, want)
	}
}

// The agent sends only what changed. A server that has no description, or
// that missed a message, cannot apply a change to state it does not have.
func TestTheFullStateIsAskedForWhenTheServerCannotTrustItsCopy(t *testing.T) {
	store := &memoryStore{agents: map[string]model.Agent{}}
	h := newHandler(store)
	heartbeat := func(seq uint64) *protobufs.AgentToServer {
		return &protobufs.AgentToServer{InstanceUid: uid, SequenceNum: seq}
	}
	full := uint64(protobufs.ServerToAgentFlags_ServerToAgentFlags_ReportFullState)

	if _, reply := post(t, h, heartbeat(7), false); reply.GetFlags()&full == 0 {
		t.Error("an agent never seen before sent a delta and was not asked for its state")
	}
	post(t, h, fullReport(8), false)
	if _, reply := post(t, h, heartbeat(9), false); reply.GetFlags()&full != 0 {
		t.Error("the next message in sequence was answered with a request for everything")
	}
	if _, reply := post(t, h, heartbeat(12), false); reply.GetFlags()&full == 0 {
		t.Error("two messages went missing and the server did not ask for the full state")
	}
}

func TestAGoodbyeIsRecordedAndForgottenOnTheNextReport(t *testing.T) {
	store := &memoryStore{agents: map[string]model.Agent{}}
	h := newHandler(store)
	post(t, h, fullReport(0), false)
	post(t, h, &protobufs.AgentToServer{InstanceUid: uid, SequenceNum: 1, AgentDisconnect: &protobufs.AgentDisconnect{}}, false)
	for _, agent := range store.agents {
		if agent.DisconnectedAt == nil {
			t.Fatal("the agent said goodbye and it was not recorded")
		}
	}
	post(t, h, fullReport(0), false)
	for _, agent := range store.agents {
		if agent.DisconnectedAt != nil {
			t.Error("an agent that reported again is still marked as gone")
		}
	}
}

func TestWhatIsNotAReportIsRefused(t *testing.T) {
	store := &memoryStore{agents: map[string]model.Agent{}}
	h := newHandler(store)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, Path, nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET = %d, want 405", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, Path, strings.NewReader("\xff\xff\xff")))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("garbage = %d, want 400", rec.Code)
	}
	if rec, _ := post(t, h, &protobufs.AgentToServer{SequenceNum: 1}, false); rec.Code != http.StatusBadRequest {
		t.Errorf("no instance_uid = %d, want 400", rec.Code)
	}

	store.fail = errors.New("connection refused")
	if rec, _ := post(t, h, fullReport(0), false); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("control plane down = %d, want 503 so the agent retries", rec.Code)
	}
}

func TestRedactKeepsWhereASecretComesFromAndDropsTheSecret(t *testing.T) {
	in := strings.Join([]string{
		"receivers:",
		"  postgresql:",
		"    password: hunter2",
		"    username: helios",
		"exporters:",
		"  otlphttp:",
		"    headers:",
		"      Authorization: \"Bearer ${env:HELIOS_API_KEY}\"",
		"      X-Token: abc123",
		"    api_key: ${env:DD_API_KEY}",
		"    endpoint: http://127.0.0.1:4318",
		"tls:",
		"  private_key: |",
	}, "\n")
	out := Redact(in)
	for _, gone := range []string{"hunter2", "abc123"} {
		if strings.Contains(out, gone) {
			t.Errorf("%q survived:\n%s", gone, out)
		}
	}
	for _, kept := range []string{"username: helios", "Bearer ${env:HELIOS_API_KEY}", "api_key: ${env:DD_API_KEY}", "endpoint: http://127.0.0.1:4318", "private_key: |"} {
		if !strings.Contains(out, kept) {
			t.Errorf("%q was lost:\n%s", kept, out)
		}
	}
}
