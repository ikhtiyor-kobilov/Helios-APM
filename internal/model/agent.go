package model

import "time"

// Agent is one OpAMP agent as it last described itself: an OpenTelemetry
// Collector on a host, or any other agent that speaks the protocol. Every
// field is the agent's own report; an empty one is one it has not sent.
type Agent struct {
	// InstanceUID is the agent's own id, hex.
	InstanceUID string `json:"instance_uid"`
	// KeyPrefix is the API key it reported with, empty without one.
	KeyPrefix string `json:"key_prefix,omitempty"`
	// Identifying is what tells this agent apart: service.name,
	// service.version, service.instance.id.
	Identifying map[string]string `json:"identifying"`
	// NonIdentifying is where it runs: host.name, os.type, host.arch.
	NonIdentifying map[string]string `json:"non_identifying"`
	// Capabilities are the OpAMP capability names the agent declared.
	Capabilities []string `json:"capabilities"`
	// Healthy is nil until the agent reports its health.
	Healthy      *bool      `json:"healthy,omitempty"`
	HealthStatus string     `json:"health_status,omitempty"`
	LastError    string     `json:"last_error,omitempty"`
	StartedAt    *time.Time `json:"started_at,omitempty"`
	// Components is the health of each pipeline and component, by the
	// agent's own names ("pipeline:metrics", "receiver:docker_stats").
	Components map[string]AgentComponent `json:"components,omitempty"`
	// EffectiveConfig is the configuration the agent runs, with secret
	// values replaced. Omitted from lists; read one agent for it.
	EffectiveConfig    string     `json:"effective_config,omitempty"`
	ConfigReportedAt   *time.Time `json:"config_reported_at,omitempty"`
	SequenceNum        uint64     `json:"-"`
	FirstSeenAt        time.Time  `json:"first_seen_at"`
	LastSeenAt         time.Time  `json:"last_seen_at"`
	DisconnectedAt     *time.Time `json:"disconnected_at,omitempty"`
	CapabilitiesBitmap uint64     `json:"-"`
}

// AgentComponent is one component's health as the agent reported it.
type AgentComponent struct {
	Healthy   bool   `json:"healthy"`
	Status    string `json:"status,omitempty"`
	LastError string `json:"last_error,omitempty"`
}

// agentCapabilities names OpAMP's AgentCapabilities bits, in bit order.
var agentCapabilities = []string{
	"reports_status",
	"accepts_remote_config",
	"reports_effective_config",
	"accepts_packages",
	"reports_package_statuses",
	"reports_own_traces",
	"reports_own_metrics",
	"reports_own_logs",
	"accepts_opamp_connection_settings",
	"accepts_other_connection_settings",
	"accepts_restart_command",
	"reports_health",
	"reports_remote_config",
	"reports_heartbeat",
	"reports_available_components",
	"reports_connection_settings_status",
}

// AgentCapabilityNames turns the bitmap an agent declared into names. A bit
// this list does not know is left out rather than guessed at.
func AgentCapabilityNames(bitmap uint64) []string {
	names := []string{}
	for bit, name := range agentCapabilities {
		if bitmap&(1<<bit) != 0 {
			names = append(names, name)
		}
	}
	return names
}
