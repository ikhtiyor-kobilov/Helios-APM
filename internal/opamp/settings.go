package opamp

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"

	"github.com/helios-io/helios/internal/model"
)

// RemoteConfigName is the name HELIOS's part of an agent's configuration is
// sent under. The supervisor merges it over the agent's own files, so each
// value here wins and every value not here keeps the file's.
const RemoteConfigName = "helios"

// Intervals are the collection intervals HELIOS offers. Shorter than 10 s
// costs the host for little; longer than 5 m leaves gaps the problem rules
// read as missing data.
var Intervals = []string{"10s", "15s", "30s", "1m", "2m", "5m"}

// LogLevels are the collector's own log levels.
var LogLevels = []string{"debug", "info", "warn", "error"}

// ValidateSettings refuses a value HELIOS does not offer. The text is shown to
// the person who chose it.
func ValidateSettings(s model.AgentSettings) error {
	if s.ContainerInterval != "" && !slices.Contains(Intervals, s.ContainerInterval) {
		return fmt.Errorf("container_interval must be one of %s", strings.Join(Intervals, ", "))
	}
	if s.HostInterval != "" && !slices.Contains(Intervals, s.HostInterval) {
		return fmt.Errorf("host_interval must be one of %s", strings.Join(Intervals, ", "))
	}
	if s.LogLevel != "" && !slices.Contains(LogLevels, s.LogLevel) {
		return fmt.Errorf("log_level must be one of %s", strings.Join(LogLevels, ", "))
	}
	return nil
}

// RenderSettings turns validated settings into the YAML the agent is sent and
// its hash. The text is never empty: a supervisor sent an empty configuration
// stops its collector, so settings with nothing set become an empty map,
// which changes nothing.
func RenderSettings(s model.AgentSettings) (body string, hash string) {
	var b strings.Builder
	b.WriteString("# Set in HELIOS (Administration → Agents). Each value here wins over the\n")
	b.WriteString("# agent's own file; everything else is the file's.\n")
	receivers := s.ContainerInterval != "" || s.HostInterval != ""
	if !receivers && s.LogLevel == "" {
		b.WriteString("{}\n")
	}
	if receivers {
		b.WriteString("receivers:\n")
		if s.ContainerInterval != "" {
			fmt.Fprintf(&b, "  docker_stats:\n    collection_interval: %s\n", s.ContainerInterval)
		}
		if s.HostInterval != "" {
			fmt.Fprintf(&b, "  hostmetrics:\n    collection_interval: %s\n", s.HostInterval)
		}
	}
	if s.LogLevel != "" {
		fmt.Fprintf(&b, "service:\n  telemetry:\n    logs:\n      level: %s\n", s.LogLevel)
	}
	body = b.String()
	sum := sha256.Sum256([]byte(body))
	return body, hex.EncodeToString(sum[:])
}

// SettingFits says whether a setting names a receiver the agent runs. Setting
// a receiver the agent does not have would add one with nothing but an
// interval, which the collector refuses, and the host would stop reporting.
func SettingFits(s model.AgentSettings, effectiveConfig string) error {
	if s.ContainerInterval != "" && !strings.Contains(effectiveConfig, "docker_stats") {
		return fmt.Errorf("this agent runs no docker_stats receiver; its container interval cannot be set")
	}
	if s.HostInterval != "" && !strings.Contains(effectiveConfig, "hostmetrics") {
		return fmt.Errorf("this agent runs no hostmetrics receiver; its host interval cannot be set")
	}
	return nil
}
