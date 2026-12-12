import type { AlertPolicy, AlertPolicyInput, AlertRule, AlertRuleInput, InstanceSettings, NotificationChannel } from '../../lib/api'

/*
 * The instance's alerting as one file: kept in git, reviewed in a pull
 * request, carried from staging to production.
 *
 * Channels are referred to by name rather than id, because ids differ between
 * two instances and a name is what a reader recognises. A channel's config is
 * left out entirely: it holds bot tokens and passwords, and the API never
 * returns them anyway.
 *
 * Import writes rules and policies only, matched by name, through the same
 * endpoints the forms use — so every write is validated and audited exactly as
 * a hand edit would be. Settings and channels travel for reference and are not
 * imported: a retention cut by a file would delete data, and a channel without
 * its secret cannot send.
 */

export const CONFIG_VERSION = 1

export interface ConfigRule extends Omit<AlertRuleInput, 'channel_ids' | 'escalation_channel_ids'> {
  channels: string[]
  escalation_channels: string[]
}

export interface ConfigPolicy extends Omit<AlertPolicyInput, 'channel_ids'> {
  channels: string[]
}

export interface ConfigFile {
  helios_config: number
  exported_at: string
  settings?: InstanceSettings | null
  channels?: { name: string; kind: string; enabled: boolean }[]
  rules: ConfigRule[]
  policies: ConfigPolicy[]
}

export interface Current {
  rules: AlertRule[]
  policies: AlertPolicy[]
  channels: NotificationChannel[]
  settings?: InstanceSettings | null
}

const namesOf = (ids: readonly number[] | null | undefined, channels: readonly NotificationChannel[]) =>
  (ids ?? []).map((id) => channels.find((channel) => channel.id === id)?.name ?? `#${id}`)

export function buildExport(current: Current, now: Date): ConfigFile {
  const { channels } = current
  return {
    helios_config: CONFIG_VERSION,
    exported_at: now.toISOString(),
    settings: current.settings ?? null,
    channels: channels.map((channel) => ({ name: channel.name, kind: channel.kind, enabled: channel.enabled })),
    rules: current.rules.map(({ id: _id, origin: _origin, channel_ids, escalation_channel_ids, ...rest }) => ({
      ...rest,
      channels: namesOf(channel_ids, channels),
      escalation_channels: namesOf(escalation_channel_ids, channels),
    })),
    policies: current.policies.map(({ id: _id, channel_ids, ...rest }) => ({ ...rest, channels: namesOf(channel_ids, channels) })),
  }
}

export type Step =
  | { kind: 'rule'; name: string; action: 'create' | 'update' | 'same'; id: number | null; input: AlertRuleInput }
  | { kind: 'policy'; name: string; action: 'create' | 'update' | 'same'; id: number | null; input: AlertPolicyInput }

export interface Plan {
  steps: Step[]
  /** A file that names channels this instance does not have: nothing is
   *  written until they exist, because a rule saved without them would page
   *  nobody. */
  missingChannels: string[]
}

/** Why a file cannot be read at all, as a catalogue key. */
export type ParseError = 'config.error.json' | 'config.error.shape' | 'config.error.version'

export function parseConfig(text: string): ConfigFile | ParseError {
  let value: unknown
  try {
    value = JSON.parse(text)
  } catch {
    return 'config.error.json'
  }
  if (typeof value !== 'object' || value === null) return 'config.error.shape'
  const file = value as Partial<ConfigFile>
  if (file.helios_config !== CONFIG_VERSION) return 'config.error.version'
  if (!Array.isArray(file.rules ?? []) || !Array.isArray(file.policies ?? [])) return 'config.error.shape'
  return { ...file, rules: file.rules ?? [], policies: file.policies ?? [] } as ConfigFile
}

/** Key order and null-versus-empty differ between what the API returns and
 *  what a person types, so both sides are compared in one canonical form. */
function canonical(value: unknown): string {
  return JSON.stringify(value, (_key, entry: unknown) => {
    if (entry === null || (Array.isArray(entry) && entry.length === 0)) return undefined
    if (entry && typeof entry === 'object' && !Array.isArray(entry)) {
      return Object.fromEntries(Object.entries(entry).sort(([a], [b]) => a.localeCompare(b)))
    }
    return entry
  })
}

/** A rule is the same rule when its name, service and environment are: two
 *  services may each have a "p99 too slow". */
const ruleKey = (rule: { name: string; service: string; environment: string }) =>
  `${rule.name}\u0000${rule.service ?? ''}\u0000${rule.environment ?? ''}`

export function planImport(file: ConfigFile, current: Current): Plan {
  const byName = new Map(current.channels.map((channel) => [channel.name, channel.id]))
  const missing = new Set<string>()
  const ids = (names: readonly string[] | undefined) =>
    (names ?? []).flatMap((name) => {
      const id = byName.get(name)
      if (id === undefined) missing.add(name)
      return id === undefined ? [] : [id]
    })

  const existingRules = new Map(current.rules.map((rule) => [ruleKey(rule), rule]))
  const existingPolicies = new Map(current.policies.map((policy) => [policy.name, policy]))
  const steps: Step[] = []

  for (const { channels, escalation_channels, ...rest } of file.rules) {
    const input: AlertRuleInput = { ...rest, channel_ids: ids(channels), escalation_channel_ids: ids(escalation_channels) }
    const found = existingRules.get(ruleKey(input))
    let action: Step['action'] = 'create'
    if (found) {
      const { id: _id, origin: _origin, ...now } = found
      action = canonical(now) === canonical(input) ? 'same' : 'update'
    }
    steps.push({ kind: 'rule', name: input.name, action, id: found?.id ?? null, input })
  }

  for (const { channels, ...rest } of file.policies) {
    const input: AlertPolicyInput = { ...rest, channel_ids: ids(channels) }
    const found = existingPolicies.get(input.name)
    let action: Step['action'] = 'create'
    if (found) {
      const { id: _id, ...now } = found
      action = canonical(now) === canonical(input) ? 'same' : 'update'
    }
    steps.push({ kind: 'policy', name: input.name, action, id: found?.id ?? null, input })
  }

  return { steps, missingChannels: [...missing] }
}
