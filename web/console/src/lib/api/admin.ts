import { apiDelete, apiGet, apiPost, apiPut } from './client'
import type { Role } from './types'

/* --- administration ------------------------------------------------------- */

export interface ServiceRef {
  name: string
  environment: string
}

export interface TeamMember {
  user_id: number
  email: string
  display_name: string
  joined_at: string
}

export interface Team {
  id: number
  name: string
  slug: string
  description: string
  created_at: string
  members: TeamMember[] | null
  services: ServiceRef[] | null
}

export type InvitationStatus = 'pending' | 'accepted' | 'expired'

export interface Invitation {
  id: number
  email: string
  role: Role
  status: InvitationStatus
  invited_by?: number
  expires_at: string
  created_at: string
}

export interface ApiKey {
  id: number
  name: string
  prefix: string
  scopes: string[]
  service?: string
  created_by: number
  last_used_at?: string
  expires_at?: string
  created_at: string
  /** The per-key ingest limits, 0 meaning unlimited. Absent from an older API,
   *  which reads as unlimited rather than as a limit of zero. */
  quota_rps?: number
  quota_bytes_per_minute?: number
}

export interface AuditEntry {
  actor_user_id?: number
  actor_api_key_id?: number
  actor: string
  action: string
  target_kind?: string
  target_id?: string
  status_code: number
  ip?: string
  user_agent?: string
  metadata?: Record<string, unknown> | null
  occurred_at: string
}

/** One signal's tier: how long its raw rows live, and how long the aggregate
 *  that outlives them does. Zero on either half means "use the instance-wide
 *  default", which is what lets a settings row written before the tier existed
 *  keep behaving exactly as it did. */
export interface PillarRetention {
  hot_days: number
  aggregated_days: number
}

export interface PillarRetentions {
  traces: PillarRetention
  logs: PillarRetention
  metrics: PillarRetention
  profiles: PillarRetention
}

export const RETENTION_PILLARS = ['traces', 'logs', 'metrics'] as const

export type RetentionPillar = (typeof RETENTION_PILLARS)[number]

export interface RetentionPolicy {
  raw_days: number
  rollup_days: number
  /** Per-pillar overrides. Absent from an older API, which reads as "no
   *  override" rather than as zeroes nobody chose. */
  pillars?: PillarRetentions
}

export interface InstanceSettings {
  instance_name: string
  otlp_http_endpoint: string
  otlp_grpc_endpoint: string
  default_environment: string
  /** What Telegram, Slack and email messages are written in: en, uz or ru.
   *  Absent from an API older than the setting. */
  notification_language?: string
  retention: RetentionPolicy
  /** Span attributes treated as business data: columns on every request list. */
  data_collectors?: string[] | null
}

export interface SettingsResponse {
  settings: InstanceSettings
  /** The storage tables whose TTL the write rewrote, empty when retention was
   *  unchanged. Rendered so the answer to "did that do anything" is on screen. */
  applied_to?: string[] | null
  /** What an unconfigured instance holds; absent from an older API. */
  defaults?: InstanceSettings
}

export interface RegistryEntry {
  id: number
  service: string
  environment: string
  display_name: string
  team: string
  tier: number
  repository_url: string
  runbook_url: string
  first_seen_at: string
  last_seen_at: string
  /** When somebody took this service out of the console. Absent is the normal
   *  case. A retired entry keeps everything else it had, `last_seen_at`
   *  included — which is what lets the registry show "retired, and still
   *  sending" rather than pretending the service stopped. */
  retired_at?: string
  /** The service.namespace telemetry last reported. */
  namespace?: string
  /** An operator's override of the namespace. Empty falls back to it. */
  application?: string
}

export interface PurgeResult {
  service: string
  environment: string
  /** The tables a delete was issued against. The deletes are background
   *  mutations, so this is what was asked, not what is already gone. */
  purged: string[] | null
  pending: boolean
}

export function getTeams(signal?: AbortSignal): Promise<{ teams: Team[] | null }> {
  return apiGet<{ teams: Team[] | null }>('/admin/teams', signal ? { signal } : {})
}

export function createTeam(input: { name: string; description: string }): Promise<Team> {
  return apiPost<Team>('/admin/teams', input)
}

export function deleteTeam(id: number): Promise<void> {
  return apiDelete<void>(`/admin/teams/${id}`)
}

/** Both setters replace the whole list. The server takes the set it is sent,
 *  so two people editing one team cannot merge into a state neither chose. */
export function setTeamMembers(id: number, userIDs: number[]): Promise<Team> {
  return apiPut<Team>(`/admin/teams/${id}/members`, { user_ids: userIDs })
}

export function setTeamServices(id: number, services: ServiceRef[]): Promise<Team> {
  return apiPut<Team>(`/admin/teams/${id}/services`, { services })
}

export function getInvitations(signal?: AbortSignal): Promise<{ invitations: Invitation[] | null }> {
  return apiGet<{ invitations: Invitation[] | null }>('/admin/invitations', signal ? { signal } : {})
}

export interface CreatedInvitation {
  invitation: Invitation
  /** The path of the link, shown once. It is not recoverable afterwards, which
   *  is why the screen keeps it on display until it is dismissed. */
  link_shown_once: string
}

export function createInvitation(input: { email: string; role: Role }): Promise<CreatedInvitation> {
  return apiPost<CreatedInvitation>('/admin/invitations', input)
}

export function deleteInvitation(id: number): Promise<void> {
  return apiDelete<void>(`/admin/invitations/${id}`)
}

export interface PendingInvitation {
  email: string
  role: Role
  expires_at: string
}

/** Both of these are called without a session: the invitee has no account yet. */
export function getInvitation(token: string): Promise<PendingInvitation> {
  return apiGet<PendingInvitation>(`/invitations/${encodeURIComponent(token)}`)
}

export function acceptInvitation(
  token: string,
  input: { display_name: string; password: string },
): Promise<{ email: string; role: Role }> {
  return apiPost<{ email: string; role: Role }>(
    `/invitations/${encodeURIComponent(token)}/accept`,
    input,
  )
}

export function getApiKeys(signal?: AbortSignal): Promise<{ api_keys: ApiKey[] | null }> {
  return apiGet<{ api_keys: ApiKey[] | null }>('/admin/api-keys', signal ? { signal } : {})
}

export interface CreatedApiKey {
  api_key: ApiKey
  key_shown_once: string
}

export function createApiKey(input: {
  name: string
  scopes: string[]
  service?: string
  /** RFC 3339; absent is a key that never expires. */
  expires_at?: string
  /** 0, or absent, is unlimited. */
  quota_rps?: number
  quota_bytes_per_minute?: number
}): Promise<CreatedApiKey> {
  return apiPost<CreatedApiKey>('/admin/api-keys', input)
}

export function revokeApiKey(id: number): Promise<void> {
  return apiDelete<void>(`/admin/api-keys/${id}`)
}

export function getAudit(
  params: { limit?: number; actor?: number; action?: string; failed?: boolean; from?: string; to?: string } = {},
  signal?: AbortSignal,
): Promise<{ entries: AuditEntry[] | null }> {
  const { failed, ...rest } = params
  return apiGet<{ entries: AuditEntry[] | null }>('/admin/audit', {
    params: { ...rest, ...(failed ? { failed: 'true' } : {}) },
    ...(signal ? { signal } : {}),
  })
}

export function getSettings(signal?: AbortSignal): Promise<SettingsResponse> {
  return apiGet<SettingsResponse>('/admin/settings', signal ? { signal } : {})
}

export function saveSettings(settings: InstanceSettings): Promise<SettingsResponse> {
  return apiPut<SettingsResponse>('/admin/settings', settings)
}

export function getRegistry(
  options: { env?: string; includeRetired?: boolean; signal?: AbortSignal } = {},
): Promise<{ services: RegistryEntry[] | null }> {
  return apiGet<{ services: RegistryEntry[] | null }>('/registry', {
    // The flag is sent only when it is on: the API reads its presence, and an
    // `include_retired=0` would switch retired services back on.
    params: { env: options.env, ...(options.includeRetired ? { include_retired: '1' } : {}) },
    ...(options.signal ? { signal: options.signal } : {}),
  })
}

/** Hides a service. Nothing is deleted and `restoreService` undoes it. */
export function retireService(service: string, environment?: string): Promise<RegistryEntry> {
  return apiDelete<RegistryEntry>(`/registry/${encodeURIComponent(service)}${envQuery(environment)}`)
}

export function restoreService(service: string, environment?: string): Promise<RegistryEntry> {
  return apiPost<RegistryEntry>(
    `/registry/${encodeURIComponent(service)}/restore${envQuery(environment)}`,
    null,
  )
}

/** Deletes a retired service's telemetry and then its registry row.
 *
 *  `confirm` has to repeat the service name — the API refuses the call
 *  otherwise, so the typed name is a requirement rather than a nicety the
 *  console could decide to skip. */
export function purgeService(
  service: string,
  input: { environment?: string; confirm: string },
): Promise<PurgeResult> {
  return apiPost<PurgeResult>(`/registry/${encodeURIComponent(service)}/purge`, {
    environment: input.environment ?? '',
    confirm: input.confirm,
  })
}

/** `?env=` for the two lifecycle calls, which take it in the URL rather than in
 *  a body — DELETE has none, and restore's body would then be the only place
 *  the pair disagreed. */
function envQuery(environment?: string): string {
  return environment ? `?env=${encodeURIComponent(environment)}` : ''
}

export function updateRegistryEntry(
  service: string,
  patch: Partial<Pick<RegistryEntry, 'display_name' | 'team' | 'tier' | 'repository_url' | 'runbook_url' | 'application'>> & {
    environment?: string
  },
): Promise<RegistryEntry> {
  return apiPut<RegistryEntry>(`/registry/${encodeURIComponent(service)}`, patch)
}
