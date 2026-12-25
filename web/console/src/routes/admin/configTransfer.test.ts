import { describe, expect, it } from 'vitest'

import type { AlertPolicy, AlertRule, NotificationChannel } from '../../lib/api'
import { buildExport, parseConfig, planImport } from './configTransfer'

const channel = (id: number, name: string): NotificationChannel =>
  ({ id, name, kind: 'telegram', enabled: true, created_at: '2026-12-01T00:00:00Z', config: { bot_token: '•••' } }) as NotificationChannel

const rule = (overrides: Partial<AlertRule> = {}): AlertRule => ({
  id: 7,
  name: 'p99 too slow',
  kind: 'threshold',
  service: 'checkout',
  environment: 'production',
  severity: 'warning',
  enabled: true,
  for_seconds: 300,
  escalate_after_seconds: 0,
  resolve_after_seconds: 0,
  repeat_every_seconds: 0,
  definition: { metric: 'latency_p99', comparator: '>', threshold: 1e9 },
  channel_ids: [1],
  escalation_channel_ids: [],
  origin: 'manual',
  ...overrides,
})

const policy = (overrides: Partial<AlertPolicy> = {}): AlertPolicy => ({
  id: 3,
  name: 'critical to on-call',
  enabled: true,
  severities: ['critical'],
  services: null,
  environments: null,
  kinds: null,
  channel_ids: [1],
  ...overrides,
})

const current = { rules: [rule()], policies: [policy()], channels: [channel(1, 'ops')] }

describe('buildExport', () => {
  it('names channels instead of numbering them, and never carries their config', () => {
    const file = buildExport(current, new Date('2026-12-13T00:00:00Z'))
    expect(file.rules[0]).toMatchObject({ name: 'p99 too slow', channels: ['ops'] })
    expect(file.rules[0]).not.toHaveProperty('id')
    expect(file.policies[0]).toMatchObject({ channels: ['ops'] })
    expect(JSON.stringify(file)).not.toContain('bot_token')
  })
})

describe('planImport', () => {
  it('reads its own export back as nothing to do', () => {
    const file = buildExport(current, new Date())
    const plan = planImport(file, current)
    expect(plan.steps.map((step) => step.action)).toEqual(['same', 'same'])
    expect(plan.missingChannels).toEqual([])
  })

  it('updates a changed rule by name and creates one it has not seen', () => {
    const file = buildExport(current, new Date())
    file.rules[0]!.for_seconds = 600
    file.rules.push({ ...file.rules[0]!, name: 'error rate', service: 'payments' })
    const plan = planImport(file, current)
    expect(plan.steps.slice(0, 2).map((step) => [step.action, step.id])).toEqual([
      ['update', 7],
      ['create', null],
    ])
  })

  it('lists a channel this instance does not have', () => {
    const file = buildExport(current, new Date())
    file.policies[0]!.channels = ['ops', 'pagers']
    expect(planImport(file, current).missingChannels).toEqual(['pagers'])
  })

  it('treats null and an empty list as the same thing', () => {
    const file = buildExport({ ...current, policies: [policy({ services: [] })] }, new Date())
    expect(planImport(file, current).steps[1]!.action).toBe('same')
  })
})

describe('parseConfig', () => {
  it('names what is wrong with a file it cannot use', () => {
    expect(parseConfig('{nope')).toBe('config.error.json')
    expect(parseConfig('{"sirius_config": 9, "rules": []}')).toBe('config.error.version')
    expect(parseConfig('{"sirius_config": 1, "rules": {}}')).toBe('config.error.shape')
    expect(parseConfig('{"sirius_config": 1}')).toMatchObject({ rules: [], policies: [] })
  })
})
