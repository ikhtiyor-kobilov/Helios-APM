package opamp

import (
	"context"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/open-telemetry/opamp-go/protobufs"
	"go.yaml.in/yaml/v3"

	"github.com/helios-io/helios/internal/model"
)

func TestOnlyTheOfferedValuesAreAccepted(t *testing.T) {
	good := model.AgentSettings{ContainerInterval: "15s", HostInterval: "1m", LogLevel: "info"}
	if err := ValidateSettings(good); err != nil {
		t.Fatalf("refused %+v: %v", good, err)
	}
	if err := ValidateSettings(model.AgentSettings{}); err != nil {
		t.Fatalf("refused empty settings: %v", err)
	}
	for _, bad := range []model.AgentSettings{
		{ContainerInterval: "1s"},
		{HostInterval: "30"},
		{LogLevel: "trace"},
		{ContainerInterval: "15s\nexporters: {}"},
	} {
		if err := ValidateSettings(bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

func TestSettingsBecomeYAMLThatSetsOnlyWhatWasChosen(t *testing.T) {
	body, hash := RenderSettings(model.AgentSettings{ContainerInterval: "30s", LogLevel: "debug"})
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatalf("not YAML: %v\n%s", err, body)
	}
	receivers := doc["receivers"].(map[string]any)
	if got := receivers["docker_stats"].(map[string]any)["collection_interval"]; got != "30s" {
		t.Errorf("docker_stats interval = %v", got)
	}
	if _, ok := receivers["hostmetrics"]; ok {
		t.Error("set hostmetrics, which nobody chose")
	}
	level := doc["service"].(map[string]any)["telemetry"].(map[string]any)["logs"].(map[string]any)["level"]
	if level != "debug" {
		t.Errorf("log level = %v", level)
	}
	again, hash2 := RenderSettings(model.AgentSettings{ContainerInterval: "30s", LogLevel: "debug"})
	if again != body || hash2 != hash || len(hash) != 64 {
		t.Errorf("same settings gave a different text or hash: %q %q", hash, hash2)
	}
}

// A supervisor stops its collector when it is sent an empty configuration.
func TestNoSettingsIsAnEmptyMapNeverAnEmptyText(t *testing.T) {
	body, _ := RenderSettings(model.AgentSettings{})
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(body), &doc); err != nil || len(doc) != 0 {
		t.Fatalf("doc = %v, err = %v", doc, err)
	}
	if strings.TrimSpace(body) == "" {
		t.Fatal("empty text")
	}
}

func TestASettingNeedsTheReceiverItChanges(t *testing.T) {
	hostOnly := "receivers:\n  hostmetrics:\n    collection_interval: 30s\n"
	if err := SettingFits(model.AgentSettings{ContainerInterval: "15s"}, hostOnly); err == nil {
		t.Error("set a docker_stats interval on an agent without docker_stats")
	}
	if err := SettingFits(model.AgentSettings{HostInterval: "15s", LogLevel: "warn"}, hostOnly); err != nil {
		t.Errorf("refused a receiver the agent runs: %v", err)
	}
}

const acceptsRemoteConfig = uint64(protobufs.AgentCapabilities_AgentCapabilities_ReportsStatus |
	protobufs.AgentCapabilities_AgentCapabilities_AcceptsRemoteConfig |
	protobufs.AgentCapabilities_AgentCapabilities_ReportsRemoteConfig)

func storeWithConfig(t *testing.T) (*memoryStore, []byte) {
	t.Helper()
	body, hash := RenderSettings(model.AgentSettings{HostInterval: "1m"})
	store := &memoryStore{agents: map[string]model.Agent{}, configs: map[string]model.AgentRemoteConfig{
		hex.EncodeToString(uid): {Settings: model.AgentSettings{HostInterval: "1m"}, Body: body, Hash: hash},
	}}
	raw, _ := hex.DecodeString(hash)
	return store, raw
}

func TestAnAgentThatTakesNoConfigurationIsNeverSentOne(t *testing.T) {
	store, _ := storeWithConfig(t)
	_, reply := post(t, newHandler(store), fullReport(0), false)
	if reply.GetRemoteConfig() != nil {
		t.Fatal("sent a configuration to a collector's own opamp extension")
	}
}

func TestTheConfigurationIsSentUntilTheAgentWorkedOnIt(t *testing.T) {
	store, hash := storeWithConfig(t)
	h := newHandler(store)

	first := fullReport(0)
	first.Capabilities = acceptsRemoteConfig
	_, reply := post(t, h, first, false)
	rc := reply.GetRemoteConfig()
	if rc == nil {
		t.Fatal("the configuration was not sent")
	}
	if string(rc.GetConfigHash()) != string(hash) {
		t.Errorf("hash = %x, want %x", rc.GetConfigHash(), hash)
	}
	sent := rc.GetConfig().GetConfigMap()[RemoteConfigName]
	if sent == nil || !strings.Contains(string(sent.GetBody()), "collection_interval: 1m") || sent.GetContentType() != "text/yaml" {
		t.Errorf("sent = %+v", sent)
	}

	// Still applying: the hash is the one sent, so it is not sent again.
	applying := &protobufs.AgentToServer{InstanceUid: uid, SequenceNum: 1, RemoteConfigStatus: &protobufs.RemoteConfigStatus{
		LastRemoteConfigHash: hash, Status: protobufs.RemoteConfigStatuses_RemoteConfigStatuses_APPLYING,
	}}
	if _, reply = post(t, h, applying, false); reply.GetRemoteConfig() != nil {
		t.Error("sent again to an agent applying it")
	}

	failed := &protobufs.AgentToServer{InstanceUid: uid, SequenceNum: 2, RemoteConfigStatus: &protobufs.RemoteConfigStatus{
		LastRemoteConfigHash: hash, Status: protobufs.RemoteConfigStatuses_RemoteConfigStatuses_FAILED,
		ErrorMessage: "invalid configuration: receivers::hostmetrics: bad",
	}}
	if _, reply = post(t, h, failed, false); reply.GetRemoteConfig() != nil {
		t.Error("sent again a configuration the agent failed to apply")
	}
	agent := store.agents[hex.EncodeToString(uid)]
	if agent.RemoteConfigStatus != "failed" || agent.RemoteConfigError != "invalid configuration: receivers::hostmetrics: bad" {
		t.Errorf("status = %q %q", agent.RemoteConfigStatus, agent.RemoteConfigError)
	}

	// Someone changes it: the new one is sent.
	body, newHash := RenderSettings(model.AgentSettings{HostInterval: "30s"})
	store.configs[hex.EncodeToString(uid)] = model.AgentRemoteConfig{Body: body, Hash: newHash}
	heartbeat := &protobufs.AgentToServer{InstanceUid: uid, SequenceNum: 3}
	if _, reply = post(t, h, heartbeat, false); hex.EncodeToString(reply.GetRemoteConfig().GetConfigHash()) != newHash {
		t.Errorf("the changed configuration was not sent: %x", reply.GetRemoteConfig().GetConfigHash())
	}
}

// A supervisor that lost its storage reports in full with no status: it runs
// only its own files now, and must be sent the configuration again.
func TestAFullReportWithoutStatusIsSentTheConfigurationAgain(t *testing.T) {
	store, hash := storeWithConfig(t)
	h := newHandler(store)
	agent := model.Agent{InstanceUID: hex.EncodeToString(uid), CapabilitiesBitmap: acceptsRemoteConfig,
		RemoteConfigHash: hex.EncodeToString(hash), RemoteConfigStatus: "applied", SequenceNum: 7}
	store.agents[agent.InstanceUID] = agent

	again := fullReport(0)
	again.Capabilities = acceptsRemoteConfig
	_, reply := post(t, h, again, false)
	if reply.GetRemoteConfig() == nil {
		t.Fatal("not sent again")
	}
	if got := store.agents[agent.InstanceUID].RemoteConfigStatus; got != "" {
		t.Errorf("status = %q, want forgotten", got)
	}
	_ = context.Background()
}

// A supervisor that could not apply a configuration rolls back and then
// reports the one it went back to as applied. Sending the failed one again
// on that would restart the collector every few seconds, for ever.
func TestARolledBackConfigurationIsNotSentAgain(t *testing.T) {
	store, bad := storeWithConfig(t)
	h := newHandler(store)
	first := fullReport(0)
	first.Capabilities = acceptsRemoteConfig
	post(t, h, first, false)

	good := []byte{0xaa, 0xbb}
	failed := &protobufs.AgentToServer{InstanceUid: uid, SequenceNum: 1, RemoteConfigStatus: &protobufs.RemoteConfigStatus{
		LastRemoteConfigHash: bad, Status: protobufs.RemoteConfigStatuses_RemoteConfigStatuses_FAILED,
		ErrorMessage: "Agent exited unexpectedly with exit code 1 while applying configuration",
	}}
	post(t, h, failed, false)
	rolledBack := &protobufs.AgentToServer{InstanceUid: uid, SequenceNum: 2, RemoteConfigStatus: &protobufs.RemoteConfigStatus{
		LastRemoteConfigHash: good, Status: protobufs.RemoteConfigStatuses_RemoteConfigStatuses_APPLIED,
	}}
	_, reply := post(t, h, rolledBack, false)
	if reply.GetRemoteConfig() != nil {
		t.Fatal("sent the configuration the agent rolled back from")
	}
	agent := store.agents[hex.EncodeToString(uid)]
	if agent.RemoteConfigFailedHash != hex.EncodeToString(bad) || agent.RemoteConfigError == "" {
		t.Errorf("the failure was forgotten: %q %q", agent.RemoteConfigFailedHash, agent.RemoteConfigError)
	}

	// Applied later for the same hash: the failure is over.
	works := &protobufs.AgentToServer{InstanceUid: uid, SequenceNum: 3, RemoteConfigStatus: &protobufs.RemoteConfigStatus{
		LastRemoteConfigHash: bad, Status: protobufs.RemoteConfigStatuses_RemoteConfigStatuses_APPLIED,
	}}
	post(t, h, works, false)
	if agent := store.agents[hex.EncodeToString(uid)]; agent.RemoteConfigFailedHash != "" || agent.RemoteConfigError != "" {
		t.Errorf("failure kept after it applied: %+v", agent)
	}
}

// The supervisor describes the agent again each time the collector restarts,
// without a status. That is not a supervisor that lost its storage.
func TestADescriptionLaterOnForgetsNoFailure(t *testing.T) {
	store, bad := storeWithConfig(t)
	h := newHandler(store)
	agent := model.Agent{InstanceUID: hex.EncodeToString(uid), CapabilitiesBitmap: acceptsRemoteConfig, SequenceNum: 4,
		Identifying: map[string]string{}, NonIdentifying: map[string]string{},
		RemoteConfigHash: "aabb", RemoteConfigStatus: "applied", RemoteConfigFailedHash: hex.EncodeToString(bad), RemoteConfigError: "invalid duration"}
	store.agents[agent.InstanceUID] = agent

	again := fullReport(5)
	again.Capabilities = acceptsRemoteConfig
	_, reply := post(t, h, again, false)
	if reply.GetRemoteConfig() != nil {
		t.Fatal("a collector restart sent the failed configuration again")
	}
	if got := store.agents[agent.InstanceUID]; got.RemoteConfigFailedHash == "" || got.RemoteConfigError == "" {
		t.Errorf("failure forgotten: %+v", got)
	}
}
