package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/helios-io/helios/internal/model"
)

// AgentStore keeps the latest OpAMP report of each agent. The collector writes
// it; the API reads it.
type AgentStore struct {
	client *Client
}

func NewAgentStore(c *Client) *AgentStore { return &AgentStore{client: c} }

const agentColumns = `instance_uid, key_prefix, identifying, non_identifying, capabilities, healthy,
	health_status, last_error, started_at, components, %s, config_reported_at, sequence_num,
	first_seen_at, last_seen_at, disconnected_at, remote_config_hash, remote_config_status, remote_config_failed_hash,
	remote_config_error`

// Agent returns one agent with its effective configuration and the remote
// configuration set for it, or model.ErrNotFound.
func (s *AgentStore) Agent(ctx context.Context, instanceUID string) (model.Agent, error) {
	row := s.client.Pool.QueryRow(ctx, "SELECT "+fmt.Sprintf(agentColumns, "effective_config")+
		" FROM agents WHERE instance_uid = $1", instanceUID)
	agent, err := scanAgent(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Agent{}, model.ErrNotFound
	}
	if err != nil {
		return model.Agent{}, err
	}
	rc, err := s.RemoteConfig(ctx, instanceUID)
	switch {
	case err == nil:
		agent.RemoteConfig = &rc
	case !errors.Is(err, model.ErrNotFound):
		return model.Agent{}, err
	}
	return agent, nil
}

// RemoteConfig is what HELIOS asks the agent to run, or model.ErrNotFound.
func (s *AgentStore) RemoteConfig(ctx context.Context, instanceUID string) (model.AgentRemoteConfig, error) {
	var (
		rc       model.AgentRemoteConfig
		settings []byte
	)
	err := s.client.Pool.QueryRow(ctx, `SELECT settings, body, hash, updated_by, updated_at
FROM agent_remote_configs WHERE instance_uid = $1`, instanceUID).Scan(&settings, &rc.Body, &rc.Hash, &rc.UpdatedBy, &rc.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.AgentRemoteConfig{}, model.ErrNotFound
	}
	if err != nil {
		return model.AgentRemoteConfig{}, fmt.Errorf("read agent remote config: %w", err)
	}
	if err := json.Unmarshal(settings, &rc.Settings); err != nil {
		return model.AgentRemoteConfig{}, fmt.Errorf("agent remote config settings: %w", err)
	}
	rc.UpdatedAt = rc.UpdatedAt.UTC()
	return rc, nil
}

// SetRemoteConfig keeps the configuration to send an agent, replacing any
// earlier one. model.ErrNotFound when the agent has never reported.
func (s *AgentStore) SetRemoteConfig(ctx context.Context, instanceUID string, rc model.AgentRemoteConfig) error {
	settings, err := json.Marshal(rc.Settings)
	if err != nil {
		return err
	}
	tag, err := s.client.Pool.Exec(ctx, `
INSERT INTO agent_remote_configs (instance_uid, settings, body, hash, updated_by, updated_at)
SELECT instance_uid, $2, $3, $4, $5, $6 FROM agents WHERE instance_uid = $1
ON CONFLICT (instance_uid) DO UPDATE SET settings = EXCLUDED.settings, body = EXCLUDED.body,
	hash = EXCLUDED.hash, updated_by = EXCLUDED.updated_by, updated_at = EXCLUDED.updated_at`,
		instanceUID, settings, rc.Body, rc.Hash, rc.UpdatedBy, rc.UpdatedAt)
	if err != nil {
		return fmt.Errorf("save agent remote config: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return model.ErrNotFound
	}
	return nil
}

// Agents lists every agent, the most recently heard from first, without the
// configuration text: a list does not need it, and it can be 256 KiB each.
func (s *AgentStore) Agents(ctx context.Context) ([]model.Agent, error) {
	rows, err := s.client.Pool.Query(ctx, "SELECT "+fmt.Sprintf(agentColumns, "''")+
		" FROM agents ORDER BY last_seen_at DESC, instance_uid")
	if err != nil {
		return nil, fmt.Errorf("list agents: %w", err)
	}
	defer rows.Close()
	agents := []model.Agent{}
	for rows.Next() {
		agent, err := scanAgent(rows)
		if err != nil {
			return nil, err
		}
		agents = append(agents, agent)
	}
	return agents, rows.Err()
}

// CountAgents is how many agents are kept.
func (s *AgentStore) CountAgents(ctx context.Context) (int, error) {
	var n int
	if err := s.client.Pool.QueryRow(ctx, "SELECT count(*) FROM agents").Scan(&n); err != nil {
		return 0, fmt.Errorf("count agents: %w", err)
	}
	return n, nil
}

// SaveAgent writes an agent's report whole: the handler has already folded
// the newest message into what was stored.
func (s *AgentStore) SaveAgent(ctx context.Context, agent model.Agent) error {
	identifying, err := json.Marshal(nonNilMap(agent.Identifying))
	if err != nil {
		return err
	}
	nonIdentifying, err := json.Marshal(nonNilMap(agent.NonIdentifying))
	if err != nil {
		return err
	}
	components := agent.Components
	if components == nil {
		components = map[string]model.AgentComponent{}
	}
	componentsJSON, err := json.Marshal(components)
	if err != nil {
		return err
	}
	firstSeen := agent.FirstSeenAt
	if firstSeen.IsZero() {
		firstSeen = agent.LastSeenAt
	}
	_, err = s.client.Pool.Exec(ctx, `
INSERT INTO agents (instance_uid, key_prefix, identifying, non_identifying, capabilities, healthy,
	health_status, last_error, started_at, components, effective_config, config_reported_at, sequence_num,
	first_seen_at, last_seen_at, disconnected_at, remote_config_hash, remote_config_status, remote_config_failed_hash,
	remote_config_error)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20)
ON CONFLICT (instance_uid) DO UPDATE SET
	key_prefix = EXCLUDED.key_prefix, identifying = EXCLUDED.identifying,
	non_identifying = EXCLUDED.non_identifying, capabilities = EXCLUDED.capabilities,
	healthy = EXCLUDED.healthy, health_status = EXCLUDED.health_status, last_error = EXCLUDED.last_error,
	started_at = EXCLUDED.started_at, components = EXCLUDED.components,
	effective_config = EXCLUDED.effective_config, config_reported_at = EXCLUDED.config_reported_at,
	sequence_num = EXCLUDED.sequence_num, last_seen_at = EXCLUDED.last_seen_at,
	disconnected_at = EXCLUDED.disconnected_at, remote_config_hash = EXCLUDED.remote_config_hash,
	remote_config_status = EXCLUDED.remote_config_status, remote_config_failed_hash = EXCLUDED.remote_config_failed_hash,
	remote_config_error = EXCLUDED.remote_config_error`,
		agent.InstanceUID, agent.KeyPrefix, identifying, nonIdentifying, int64(agent.CapabilitiesBitmap), agent.Healthy,
		agent.HealthStatus, agent.LastError, agent.StartedAt, componentsJSON, agent.EffectiveConfig, agent.ConfigReportedAt,
		int64(agent.SequenceNum), firstSeen, agent.LastSeenAt, agent.DisconnectedAt,
		agent.RemoteConfigHash, agent.RemoteConfigStatus, agent.RemoteConfigFailedHash, agent.RemoteConfigError)
	if err != nil {
		return fmt.Errorf("save agent: %w", err)
	}
	return nil
}

func nonNilMap(m map[string]string) map[string]string {
	if m == nil {
		return map[string]string{}
	}
	return m
}

func scanAgent(row pgx.Row) (model.Agent, error) {
	var (
		agent                               model.Agent
		identifying, nonIdentifying, comps  []byte
		capabilities, sequence              int64
		startedAt, configAt, disconnectedAt *time.Time
	)
	if err := row.Scan(&agent.InstanceUID, &agent.KeyPrefix, &identifying, &nonIdentifying, &capabilities, &agent.Healthy,
		&agent.HealthStatus, &agent.LastError, &startedAt, &comps, &agent.EffectiveConfig, &configAt, &sequence,
		&agent.FirstSeenAt, &agent.LastSeenAt, &disconnectedAt,
		&agent.RemoteConfigHash, &agent.RemoteConfigStatus, &agent.RemoteConfigFailedHash, &agent.RemoteConfigError); err != nil {
		return model.Agent{}, err
	}
	if err := json.Unmarshal(identifying, &agent.Identifying); err != nil {
		return model.Agent{}, fmt.Errorf("agent identifying attributes: %w", err)
	}
	if err := json.Unmarshal(nonIdentifying, &agent.NonIdentifying); err != nil {
		return model.Agent{}, fmt.Errorf("agent attributes: %w", err)
	}
	if err := json.Unmarshal(comps, &agent.Components); err != nil {
		return model.Agent{}, fmt.Errorf("agent components: %w", err)
	}
	agent.CapabilitiesBitmap = uint64(capabilities)
	agent.Capabilities = model.AgentCapabilityNames(agent.CapabilitiesBitmap)
	agent.SequenceNum = uint64(sequence)
	agent.StartedAt, agent.ConfigReportedAt, agent.DisconnectedAt = utcPtr(startedAt), utcPtr(configAt), utcPtr(disconnectedAt)
	agent.FirstSeenAt, agent.LastSeenAt = agent.FirstSeenAt.UTC(), agent.LastSeenAt.UTC()
	return agent, nil
}

func utcPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}
