import { apiGet } from './client'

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
}

export function getAgents(signal?: AbortSignal): Promise<{ agents: Agent[] | null; now: string }> {
  return apiGet('/agents', signal ? { signal } : {})
}

export function getAgent(uid: string, signal?: AbortSignal): Promise<Agent> {
  return apiGet(`/agents/${encodeURIComponent(uid)}`, signal ? { signal } : {})
}
