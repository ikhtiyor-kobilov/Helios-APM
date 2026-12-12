import type { InstanceSettings, RetentionPillar, RetentionPolicy } from '../../lib/api'
import { RETENTION_PILLARS } from '../../lib/api'

/*
 * What a settings save would change, worked out before it is sent.
 *
 * The settings page is one form saved at once, and its retention numbers are
 * TTLs the server pushes into ClickHouse: lowering one deletes every row older
 * than the new number at the next merge, and nothing brings it back. So the
 * save is shown as a list of before → after first, and a shrink is called out
 * by name. Pure functions, so the rules are tested without a page.
 */

export interface SettingChange {
  /** The field's catalogue key, for the label. */
  labelKey: string
  /** The pillar, for a per-pillar tier ("traces"). */
  pillar?: string
  from: string
  to: string
}

const FIELDS: { key: keyof InstanceSettings; labelKey: string }[] = [
  { key: 'instance_name', labelKey: 'settings.instanceName' },
  { key: 'otlp_http_endpoint', labelKey: 'settings.otlpHttp' },
  { key: 'otlp_grpc_endpoint', labelKey: 'settings.otlpGrpc' },
  { key: 'default_environment', labelKey: 'settings.defaultEnv' },
  { key: 'notification_language', labelKey: 'settings.notifyLanguage' },
  { key: 'data_collectors', labelKey: 'settings.dataCollectors' },
]

/** A value as the list prints it: collectors trimmed and joined, the blank
 *  ones the server drops left out, so typing a trailing comma is no change. */
export function shown(value: unknown): string {
  if (Array.isArray(value)) {
    return value
      .map((item) => String(item).trim())
      .filter(Boolean)
      .join(', ')
  }
  return value === undefined || value === null ? '' : String(value)
}

/** One pillar's tier as the server resolves it: each half that is 0 falls
 *  back to the instance-wide number on its own (model.RetentionPolicy.For). */
export function resolveTier(policy: RetentionPolicy, pillar: RetentionPillar): { hot: number; aggregated: number } {
  const tier = policy.pillars?.[pillar] ?? { hot_days: 0, aggregated_days: 0 }
  return {
    hot: tier.hot_days > 0 ? tier.hot_days : policy.raw_days,
    aggregated: tier.aggregated_days > 0 ? tier.aggregated_days : policy.rollup_days,
  }
}

export function settingChanges(before: InstanceSettings, after: InstanceSettings): SettingChange[] {
  const changes: SettingChange[] = []
  for (const field of FIELDS) {
    const from = shown(before[field.key])
    const to = shown(after[field.key])
    if (from !== to) changes.push({ labelKey: field.labelKey, from, to })
  }
  const r0 = before.retention
  const r1 = after.retention
  if (r0.raw_days !== r1.raw_days) changes.push({ labelKey: 'settings.rawDays', from: String(r0.raw_days), to: String(r1.raw_days) })
  if (r0.rollup_days !== r1.rollup_days) changes.push({ labelKey: 'settings.rollupDays', from: String(r0.rollup_days), to: String(r1.rollup_days) })
  for (const pillar of RETENTION_PILLARS) {
    const a = r0.pillars?.[pillar] ?? { hot_days: 0, aggregated_days: 0 }
    const b = r1.pillars?.[pillar] ?? { hot_days: 0, aggregated_days: 0 }
    if (a.hot_days !== b.hot_days) changes.push({ labelKey: 'settings.hot', pillar, from: String(a.hot_days), to: String(b.hot_days) })
    if (a.aggregated_days !== b.aggregated_days) {
      changes.push({ labelKey: 'settings.aggregated', pillar, from: String(a.aggregated_days), to: String(b.aggregated_days) })
    }
  }
  return changes
}

export interface RetentionShrink {
  pillar: RetentionPillar
  half: 'hot' | 'aggregated'
  from: number
  to: number
}

/** Every pillar half whose effective window gets shorter: the data it would
 *  delete. Resolved, so lowering the instance default shows up on each pillar
 *  that falls back to it, and an override that keeps a pillar where it was
 *  does not. */
export function retentionShrinks(before: RetentionPolicy, after: RetentionPolicy): RetentionShrink[] {
  const shrinks: RetentionShrink[] = []
  for (const pillar of RETENTION_PILLARS) {
    const a = resolveTier(before, pillar)
    const b = resolveTier(after, pillar)
    if (b.hot < a.hot) shrinks.push({ pillar, half: 'hot', from: a.hot, to: b.hot })
    if (b.aggregated < a.aggregated) shrinks.push({ pillar, half: 'aggregated', from: a.aggregated, to: b.aggregated })
  }
  return shrinks
}
