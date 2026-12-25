import type { AdminSecurity, Agent, AlertPolicy, ApiKey, AuditEntry, InstanceSettings, NotificationChannel, SystemHealth } from '../../lib/api'
import type { AdminUser, Invitation, RegistryEntry, Team } from '../../lib/api'
import type { Health } from '../../lib/health'
import type { Attention } from './attention'
import { diskHealth, workerState } from './systemHealth'

/*
 * What the control page knows about the instance, read once by AdminLayout
 * and shared with its pages through the outlet: the sidebar's badges and the
 * home page's panels are the same lists, and reading them twice made the
 * page slower to open than any screen it leads to.
 *
 * Every list is read only with the permission for it and is null otherwise,
 * so the judgments below say nothing about what they cannot see rather than
 * "none".
 */

export interface Overview {
  users: AdminUser[] | null
  invitations: Invitation[] | null
  teams: Team[] | null
  keys: ApiKey[] | null
  registry: RegistryEntry[] | null
  channels: NotificationChannel[] | null
  policies: AlertPolicy[] | null
  settings: InstanceSettings | null
  system: SystemHealth | null
  agents: Agent[] | null
  audit: AuditEntry[] | null
  security: AdminSecurity | null
}

export interface SetupStep {
  key: 'endpoint' | 'service' | 'channel' | 'policy' | 'person' | 'key'
  done: boolean
  to: string
}

/*
 * The first things a new instance needs, in the order they are usually done:
 * an address services can reach, a service sending, somewhere for alerts to
 * go, a policy that sends them there, a second person, and a key for the
 * pipelines. A step whose list cannot be read is left out, not counted as
 * missing; null when there is nothing to show.
 */
export function setupSteps(o: Overview): SetupStep[] | null {
  const steps: SetupStep[] = []
  if (o.settings) steps.push({ key: 'endpoint', done: Boolean(o.settings.otlp_http_endpoint || o.settings.otlp_grpc_endpoint), to: '/admin/settings' })
  if (o.registry) steps.push({ key: 'service', done: o.registry.some((entry) => !entry.retired_at), to: '/admin/registry' })
  if (o.channels) steps.push({ key: 'channel', done: o.channels.length > 0, to: '/admin/channels' })
  if (o.policies) steps.push({ key: 'policy', done: o.policies.length > 0, to: '/admin/policies' })
  if (o.users) {
    const people = o.users.filter((user) => user.is_active).length
    steps.push({ key: 'person', done: people > 1 || (o.invitations ?? []).some((inv) => inv.status === 'pending'), to: '/admin/invitations' })
  }
  if (o.keys) steps.push({ key: 'key', done: o.keys.length > 0, to: '/admin/keys' })
  return steps.length > 0 ? steps : null
}

export interface SystemSign {
  key: 'ready' | 'disk' | 'workers' | 'notifications' | 'agents'
  health: Health
  /** Parameters for the sentence: a count, a share, a name. */
  params: Record<string, string | number>
  to: string
}

/** How SIRIUS itself stands, one line per part, from /system and /agents. */
export function systemSigns(system: SystemHealth | null, agents: Agent[] | null): SystemSign[] {
  const signs: SystemSign[] = []
  if (system) {
    const down = system.ready.filter((check) => !check.ok)
    signs.push({ key: 'ready', health: down.length > 0 ? 'critical' : 'ok', params: { count: down.length, names: down.map((check) => check.name).join(', ') }, to: '/admin/system' })
    const disks = system.storage?.disks ?? []
    if (disks.length > 0) {
      // The fullest disk is the one that stops inserts first.
      const worst = disks.reduce((a, b) => (a.free_bytes / Math.max(1, a.total_bytes) <= b.free_bytes / Math.max(1, b.total_bytes) ? a : b))
      const free = worst.total_bytes > 0 ? Math.round((worst.free_bytes / worst.total_bytes) * 100) : 0
      signs.push({ key: 'disk', health: diskHealth(worst.free_bytes, worst.total_bytes), params: { free }, to: '/admin/system' })
    }
    const failing = system.workers.filter((worker) => workerState(worker) === 'failing').length
    signs.push({ key: 'workers', health: failing > 0 ? 'critical' : 'ok', params: { count: failing }, to: '/admin/system' })
    if (system.notifications) {
      signs.push({ key: 'notifications', health: system.notifications.failed > 0 ? 'warn' : 'ok', params: { count: system.notifications.failed }, to: '/admin/channels' })
    }
  }
  if (agents && agents.length > 0) {
    const off = agents.filter((agent) => agent.disconnected_at || agent.healthy === false).length
    signs.push({ key: 'agents', health: off > 0 ? 'warn' : 'ok', params: { count: off, total: agents.length }, to: '/admin/agents' })
  }
  return signs
}

/** The number on a sidebar entry: what the attention list sends there, and
 *  whether any of it is a problem. */
export function badgeFor(path: string, items: readonly Attention[]): { count: number; warn: boolean } | null {
  const mine = items.filter((item) => item.to === path || item.to.startsWith(`${path}?`))
  if (mine.length === 0) return null
  return { count: mine.reduce((sum, item) => sum + item.count, 0), warn: mine.some((item) => item.level === 'warn') }
}
