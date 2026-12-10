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

	// RemoteConfig is what HELIOS asks this agent to run on top of its own
	// files. Nil until someone sets it; only an agent that accepts remote
	// configuration (one under an OpAMP supervisor) is ever sent it.
	RemoteConfig *AgentRemoteConfig `json:"remote_config,omitempty"`
	// What the agent last said about the remote configuration: the hash it
	// works on, and whether it is applying, applied or failed to apply it.
	RemoteConfigHash   string `json:"remote_config_hash,omitempty"`
	RemoteConfigStatus string `json:"remote_config_status,omitempty"`
	// The last configuration the agent failed to apply, and its own error.
	// Kept apart because a supervisor that rolls back then reports the
	// configuration it went back to as applied: without this the server would
	// see an agent that never got the new one and send it again, for ever.
	RemoteConfigFailedHash string `json:"remote_config_failed_hash,omitempty"`
	RemoteConfigError      string `json:"remote_config_error,omitempty"`
}

// The OpAMP AcceptsRemoteConfig capability bit.
const agentAcceptsRemoteConfig = 1 << 1

// AcceptsRemoteConfig says whether the agent declared it takes configuration
// from the server. A collector's own opamp extension does not; a supervisor
// does.
func (a Agent) AcceptsRemoteConfig() bool {
	return a.CapabilitiesBitmap&agentAcceptsRemoteConfig != 0
}

// AgentSettings are the few things HELIOS can change on an agent. Each one is
// a value the agent's own file already sets; an empty field leaves the file's
// value alone. There is deliberately no free-form configuration: one wrong
// line in a collector's file stops a host's telemetry.
type AgentSettings struct {
	// ContainerInterval is how often docker_stats reads the containers.
	ContainerInterval string `json:"container_interval,omitempty"`
	// HostInterval is how often hostmetrics reads the host.
	HostInterval string `json:"host_interval,omitempty"`
	// LogLevel is the collector's own log level.
	LogLevel string `json:"log_level,omitempty"`
}

// AgentRemoteConfig is the configuration HELIOS sends one agent: the settings
// someone chose, the YAML they become and its hash.
type AgentRemoteConfig struct {
	Settings  AgentSettings `json:"settings"`
	Body      string        `json:"body"`
	Hash      string        `json:"hash"`
	UpdatedBy string        `json:"updated_by,omitempty"`
	UpdatedAt time.Time     `json:"updated_at"`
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
