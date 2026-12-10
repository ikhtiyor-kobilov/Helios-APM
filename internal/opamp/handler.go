// Package opamp is the server half of OpAMP (the Open Agent Management
// Protocol) over plain HTTP: an agent, typically an OpenTelemetry Collector
// with its opamp extension, POSTs what it is, how it is doing and the
// configuration it runs, and HELIOS keeps the latest of each.
//
// HELIOS also offers remote configuration, but only the few settings in
// settings.go, and only to an agent that declared it accepts configuration
// (an OpAMP supervisor around a collector). A collector's own opamp extension
// does not, and is never sent any. It offers no packages. What the console
// shows is exactly what the agent reported.
package opamp

import (
	"compress/gzip"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/open-telemetry/opamp-go/protobufs"
	"google.golang.org/protobuf/proto"

	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/otlp"
)

// Path is where the collector serves OpAMP, beside the OTLP paths so an agent
// reaches it at the same address and with the same key.
const Path = "/v1/opamp"

const (
	// maxBody bounds one message. A status report is a few kilobytes; the
	// largest part is the effective configuration.
	maxBody = 4 << 20
	// maxConfig bounds the configuration kept for one agent.
	maxConfig = 256 << 10
	// maxComponents bounds the component health kept for one agent.
	maxComponents = 200
	// maxAgents bounds how many agents are kept. The path takes reports
	// without a key when keys are optional, and every new instance_uid is a
	// row: without a bound anybody could fill the table.
	maxAgents = 1000
)

// errTooManyAgents refuses a new agent past maxAgents.
var errTooManyAgents = errors.New("opamp: the agent limit is reached")

// Store keeps the latest report of each agent.
type Store interface {
	// Agent returns one agent, or model.ErrNotFound.
	Agent(ctx context.Context, instanceUID string) (model.Agent, error)
	SaveAgent(ctx context.Context, agent model.Agent) error
	// CountAgents is how many agents are kept.
	CountAgents(ctx context.Context) (int, error)
	// RemoteConfig is what HELIOS asks the agent to run, or
	// model.ErrNotFound when nobody has set anything.
	RemoteConfig(ctx context.Context, instanceUID string) (model.AgentRemoteConfig, error)
}

// Handler serves the OpAMP HTTP transport.
type Handler struct {
	store  Store
	logger *slog.Logger
	now    func() time.Time
}

// NewHandler returns the handler for Path.
func NewHandler(store Store, logger *slog.Logger) *Handler {
	if logger == nil {
		logger = slog.Default()
	}
	return &Handler{store: store, logger: logger, now: time.Now}
}

// The capabilities HELIOS answers with: it takes status and the effective
// configuration, and offers remote configuration.
const serverCapabilities = uint64(protobufs.ServerCapabilities_ServerCapabilities_AcceptsStatus |
	protobufs.ServerCapabilities_ServerCapabilities_AcceptsEffectiveConfig |
	protobufs.ServerCapabilities_ServerCapabilities_OffersRemoteConfig)

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "OpAMP over HTTP is a POST", http.StatusMethodNotAllowed)
		return
	}
	body, status, err := readBody(r)
	if err != nil {
		http.Error(w, err.Error(), status)
		return
	}
	var msg protobufs.AgentToServer
	if err := proto.Unmarshal(body, &msg); err != nil {
		http.Error(w, "the body is not an OpAMP AgentToServer message", http.StatusBadRequest)
		return
	}
	if len(msg.GetInstanceUid()) == 0 {
		http.Error(w, "the message has no instance_uid", http.StatusBadRequest)
		return
	}

	reply, err := h.handle(r.Context(), &msg, otlp.KeyPrefixFromContext(r.Context()))
	if errors.Is(err, errTooManyAgents) {
		h.logger.Warn("opamp agent refused: the agent limit is reached", "limit", maxAgents)
		http.Error(w, err.Error(), http.StatusTooManyRequests)
		return
	}
	if err != nil {
		// The control plane did not answer. 503 makes the agent retry with
		// the same message rather than move on as if it had been kept.
		h.logger.Warn("opamp report not kept", "error", err)
		http.Error(w, "the control plane is unavailable", http.StatusServiceUnavailable)
		return
	}
	out, err := proto.Marshal(reply)
	if err != nil {
		http.Error(w, "the reply could not be encoded", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/x-protobuf")
	_, _ = w.Write(out)
}

func readBody(r *http.Request) ([]byte, int, error) {
	var reader io.Reader = http.MaxBytesReader(nil, r.Body, maxBody)
	if strings.EqualFold(r.Header.Get("Content-Encoding"), "gzip") {
		gz, err := gzip.NewReader(reader)
		if err != nil {
			return nil, http.StatusBadRequest, errors.New("the body is not gzip")
		}
		defer gz.Close()
		reader = io.LimitReader(gz, maxBody+1)
	}
	body, err := io.ReadAll(reader)
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) || len(body) > maxBody {
		return nil, http.StatusRequestEntityTooLarge, fmt.Errorf("the message is over %d bytes", maxBody)
	}
	if err != nil {
		return nil, http.StatusBadRequest, errors.New("the body could not be read")
	}
	return body, 0, nil
}

// handle folds one message into the agent's stored report and says what to
// answer.
func (h *Handler) handle(ctx context.Context, msg *protobufs.AgentToServer, keyPrefix string) (*protobufs.ServerToAgent, error) {
	uid := hex.EncodeToString(msg.GetInstanceUid())
	agent, err := h.store.Agent(ctx, uid)
	known := err == nil
	if err != nil && !errors.Is(err, model.ErrNotFound) {
		return nil, err
	}
	if !known {
		n, err := h.store.CountAgents(ctx)
		if err != nil {
			return nil, err
		}
		if n >= maxAgents {
			return nil, errTooManyAgents
		}
	}
	now := h.now().UTC()
	full := Apply(&agent, msg, known, now)
	if keyPrefix != "" {
		agent.KeyPrefix = keyPrefix
	}
	if err := h.store.SaveAgent(ctx, agent); err != nil {
		return nil, err
	}

	reply := &protobufs.ServerToAgent{InstanceUid: msg.GetInstanceUid(), Capabilities: serverCapabilities}
	if full {
		// The agent sends only what changed. When the server's copy cannot be
		// trusted to be the base of that change, it asks for everything.
		reply.Flags = uint64(protobufs.ServerToAgentFlags_ServerToAgentFlags_ReportFullState)
	}
	if agent.AcceptsRemoteConfig() {
		reply.RemoteConfig = h.remoteConfig(ctx, agent)
	}
	return reply, nil
}

// remoteConfig is the configuration to send, or nil when the agent already
// worked on it. "Worked on" includes failing: an agent that could not apply a
// configuration is not sent it again until someone changes it, and its error
// stays on the console. A supervisor that rolled back reports the older
// configuration as applied, so the failed hash is checked on its own. A store that cannot answer sends nothing this time
// rather than refuse the agent's report.
func (h *Handler) remoteConfig(ctx context.Context, agent model.Agent) *protobufs.AgentRemoteConfig {
	rc, err := h.store.RemoteConfig(ctx, agent.InstanceUID)
	if err != nil {
		if !errors.Is(err, model.ErrNotFound) {
			h.logger.Warn("opamp remote config not read", "agent", agent.InstanceUID, "error", err)
		}
		return nil
	}
	if rc.Hash == agent.RemoteConfigHash || rc.Hash == agent.RemoteConfigFailedHash {
		return nil
	}
	hash, err := hex.DecodeString(rc.Hash)
	if err != nil {
		h.logger.Warn("opamp remote config hash is not hex", "agent", agent.InstanceUID)
		return nil
	}
	return &protobufs.AgentRemoteConfig{
		Config: &protobufs.AgentConfigMap{ConfigMap: map[string]*protobufs.AgentConfigObject{
			RemoteConfigName: {Body: []byte(rc.Body), ContentType: "text/yaml"},
		}},
		ConfigHash: hash,
	}
}

// Apply folds one AgentToServer message into an agent's report, and says
// whether the server needs the agent's full state: the agent is new and did
// not describe itself, or a message went missing between this one and the
// last one kept.
func Apply(agent *model.Agent, msg *protobufs.AgentToServer, known bool, now time.Time) bool {
	if !known {
		*agent = model.Agent{
			InstanceUID:    hex.EncodeToString(msg.GetInstanceUid()),
			Identifying:    map[string]string{},
			NonIdentifying: map[string]string{},
			FirstSeenAt:    now,
		}
	}
	missed := !known || msg.GetSequenceNum() != agent.SequenceNum+1
	full := missed && msg.GetAgentDescription() == nil

	if d := msg.GetAgentDescription(); d != nil {
		agent.Identifying = attributes(d.GetIdentifyingAttributes())
		agent.NonIdentifying = attributes(d.GetNonIdentifyingAttributes())
	}
	if c := msg.GetCapabilities(); c != 0 {
		agent.CapabilitiesBitmap = c
		agent.Capabilities = model.AgentCapabilityNames(c)
	}
	if health := msg.GetHealth(); health != nil {
		healthy := health.GetHealthy()
		agent.Healthy = &healthy
		agent.HealthStatus = health.GetStatus()
		agent.LastError = health.GetLastError()
		agent.StartedAt = nil
		if ns := health.GetStartTimeUnixNano(); ns > 0 {
			started := time.Unix(0, int64(ns)).UTC()
			agent.StartedAt = &started
		}
		agent.Components = map[string]model.AgentComponent{}
		flattenComponents(agent.Components, "", health.GetComponentHealthMap())
	}
	if config := msg.GetEffectiveConfig(); config != nil {
		agent.EffectiveConfig = configText(config)
		reported := now
		agent.ConfigReportedAt = &reported
	}
	// A supervisor's first message (sequence 0) carries the status it kept
	// on disk. One without a status has none (a new supervisor, or one that
	// lost its storage): what it worked on before is forgotten, so the
	// configuration is sent again. A later description without a status is
	// only the collector restarting, and forgets nothing: forgetting there
	// sent a configuration the agent had rolled back from, again and again.
	if status := msg.GetRemoteConfigStatus(); status != nil {
		hash := hex.EncodeToString(status.GetLastRemoteConfigHash())
		agent.RemoteConfigHash = hash
		agent.RemoteConfigStatus = remoteConfigStatus(status.GetStatus())
		switch status.GetStatus() {
		case protobufs.RemoteConfigStatuses_RemoteConfigStatuses_FAILED:
			agent.RemoteConfigFailedHash, agent.RemoteConfigError = hash, status.GetErrorMessage()
		case protobufs.RemoteConfigStatuses_RemoteConfigStatuses_APPLIED:
			// The one that failed works now. Applied for another hash is the
			// rollback, and the failure stands.
			if hash == agent.RemoteConfigFailedHash {
				agent.RemoteConfigFailedHash, agent.RemoteConfigError = "", ""
			}
		}
	} else if msg.GetSequenceNum() == 0 && msg.GetAgentDescription() != nil {
		agent.RemoteConfigHash, agent.RemoteConfigStatus = "", ""
		agent.RemoteConfigFailedHash, agent.RemoteConfigError = "", ""
	}
	agent.DisconnectedAt = nil
	if msg.GetAgentDisconnect() != nil {
		gone := now
		agent.DisconnectedAt = &gone
	}
	agent.SequenceNum = msg.GetSequenceNum()
	agent.LastSeenAt = now
	return full
}

func remoteConfigStatus(s protobufs.RemoteConfigStatuses) string {
	switch s {
	case protobufs.RemoteConfigStatuses_RemoteConfigStatuses_APPLYING:
		return "applying"
	case protobufs.RemoteConfigStatuses_RemoteConfigStatuses_APPLIED:
		return "applied"
	case protobufs.RemoteConfigStatuses_RemoteConfigStatuses_FAILED:
		return "failed"
	default:
		return ""
	}
}

func attributes(kvs []*protobufs.KeyValue) map[string]string {
	out := make(map[string]string, len(kvs))
	for _, kv := range kvs {
		if kv.GetKey() == "" {
			continue
		}
		out[kv.GetKey()] = anyValue(kv.GetValue())
	}
	return out
}

func anyValue(v *protobufs.AnyValue) string {
	switch x := v.GetValue().(type) {
	case *protobufs.AnyValue_StringValue:
		return x.StringValue
	case *protobufs.AnyValue_IntValue:
		return strconv.FormatInt(x.IntValue, 10)
	case *protobufs.AnyValue_DoubleValue:
		return strconv.FormatFloat(x.DoubleValue, 'g', -1, 64)
	case *protobufs.AnyValue_BoolValue:
		return strconv.FormatBool(x.BoolValue)
	default:
		return ""
	}
}

// flattenComponents keeps a nested health map as one level, each name the
// path to it ("pipeline:metrics/receiver:docker_stats").
func flattenComponents(out map[string]model.AgentComponent, prefix string, health map[string]*protobufs.ComponentHealth) {
	names := make([]string, 0, len(health))
	for name := range health {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if len(out) >= maxComponents {
			return
		}
		c := health[name]
		path := name
		if prefix != "" {
			path = prefix + "/" + name
		}
		out[path] = model.AgentComponent{Healthy: c.GetHealthy(), Status: c.GetStatus(), LastError: c.GetLastError()}
		flattenComponents(out, path, c.GetComponentHealthMap())
	}
}

// configText is the effective configuration as one text, secrets replaced.
// A collector reports one file under the empty name; an agent with several
// gets each under a comment naming it.
func configText(config *protobufs.EffectiveConfig) string {
	files := config.GetConfigMap().GetConfigMap()
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	var b strings.Builder
	for _, name := range names {
		if len(files) > 1 {
			fmt.Fprintf(&b, "# %s\n", name)
		}
		// Each file on its own: one that is not YAML cannot be redacted, and
		// is left out rather than kept with whatever secrets it holds.
		clean, ok := Redact(string(files[name].GetBody()))
		if !ok {
			clean = "# not kept: HELIOS could not read this file as YAML, so it could not take its secrets out\n"
		}
		b.WriteString(clean)
		if b.Len() > 0 && !strings.HasSuffix(b.String(), "\n") {
			b.WriteByte('\n')
		}
	}
	text := b.String()
	if len(text) > maxConfig {
		text = text[:maxConfig] + "\n# … cut at 256 KiB\n"
	}
	return text
}
