import { apiGet, apiPut } from './client'

/** One OpAMP agent as it last described itself. Every field is the agent's
 *  own report; one it never sent is absent. */
export interface Agent {
  instance_uid: string
  key_prefix?: string
  identifying: Record<string, string>
  non_identifying: Record<string, string>
  capabilities: string[]
  /** Absent until the agent reports its health. */
  healthy?: boolean
  health_status?: string
  last_error?: string
  started_at?: string
  components?: Record<string, { healthy: boolean; status?: string; last_error?: string }>
  /** Only when one agent is read, secrets replaced. */
  effective_config?: string
  config_reported_at?: string
  first_seen_at: string
  last_seen_at: string
  disconnected_at?: string
  /** What HELIOS asks the agent to run on top of its own files; absent until
   *  someone sets it. Only one agent read carries it. */
  remote_config?: AgentRemoteConfig
  /** The agent's own word on the remote configuration. */
  remote_config_hash?: string
  remote_config_status?: 'applying' | 'applied' | 'failed'
  /** The last hash the agent failed to apply, and its own error. A
   *  supervisor that rolled back reports the older one as applied. */
  remote_config_failed_hash?: string
  remote_config_error?: string
}

/** The few values HELIOS can change on an agent; an empty one keeps the
 *  agent's own file. */
export interface AgentSettings {
  container_interval?: string
  host_interval?: string
  log_level?: string
}

export interface AgentRemoteConfig {
  settings: AgentSettings
  body: string
  hash: string
  updated_by?: string
  updated_at: string
}

/** The values the server accepts (internal/opamp/settings.go). */
export const AGENT_INTERVALS = ['10s', '15s', '30s', '1m', '2m', '5m'] as const
export const AGENT_LOG_LEVELS = ['debug', 'info', 'warn', 'error'] as const

/** An agent under an OpAMP supervisor declares this; a collector's own opamp
 *  extension does not, and cannot be changed from HELIOS. */
export function acceptsRemoteConfig(agent: Agent): boolean {
  return agent.capabilities.includes('accepts_remote_config')
}

export function getAgents(signal?: AbortSignal): Promise<{ agents: Agent[] | null; now: string }> {
  return apiGet('/agents', signal ? { signal } : {})
}

export function getAgent(uid: string, signal?: AbortSignal): Promise<Agent> {
  return apiGet(`/agents/${encodeURIComponent(uid)}`, signal ? { signal } : {})
}

export function putAgentConfig(uid: string, settings: AgentSettings): Promise<Agent> {
  return apiPut(`/agents/${encodeURIComponent(uid)}/config`, settings)
}
