import { describe, expect, it } from 'vitest'

import type { InstanceSettings } from '../../lib/api'
import { resolveTier, retentionShrinks, settingChanges } from './settingsDiff'

const base: InstanceSettings = {
  instance_name: 'HELIOS',
  otlp_http_endpoint: '',
  otlp_grpc_endpoint: '',
  default_environment: 'production',
  notification_language: 'en',
  data_collectors: ['user.id'],
  retention: { raw_days: 7, rollup_days: 30 },
}

describe('what a settings save changes', () => {
  it('lists each changed field once, before and after', () => {
    const after = { ...base, instance_name: 'Acme', data_collectors: ['user.id', ' tenant ', ''], retention: { raw_days: 14, rollup_days: 30 } }
    expect(settingChanges(base, after)).toEqual([
      { labelKey: 'settings.instanceName', from: 'HELIOS', to: 'Acme' },
      { labelKey: 'settings.dataCollectors', from: 'user.id', to: 'user.id, tenant' },
      { labelKey: 'settings.rawDays', from: '7', to: '14' },
    ])
  })

  it('is no change when only blanks were typed into the collectors', () => {
    expect(settingChanges(base, { ...base, data_collectors: ['user.id', ''] })).toEqual([])
  })

  it('resolves a pillar half that is 0 to the instance default', () => {
    const policy = { raw_days: 7, rollup_days: 30, pillars: { traces: { hot_days: 2, aggregated_days: 0 }, logs: { hot_days: 0, aggregated_days: 0 }, metrics: { hot_days: 0, aggregated_days: 90 }, profiles: { hot_days: 0, aggregated_days: 0 } } }
    expect(resolveTier(policy, 'traces')).toEqual({ hot: 2, aggregated: 30 })
    expect(resolveTier(policy, 'metrics')).toEqual({ hot: 7, aggregated: 90 })
  })

  it('names every pillar a lower default would cut, and none an override protects', () => {
    const before = { raw_days: 7, rollup_days: 30, pillars: { traces: { hot_days: 0, aggregated_days: 0 }, logs: { hot_days: 7, aggregated_days: 0 }, metrics: { hot_days: 0, aggregated_days: 0 }, profiles: { hot_days: 0, aggregated_days: 0 } } }
    const after = { ...before, raw_days: 3 }
    expect(retentionShrinks(before, after)).toEqual([
      { pillar: 'traces', half: 'hot', from: 7, to: 3 },
      { pillar: 'metrics', half: 'hot', from: 7, to: 3 },
    ])
    expect(retentionShrinks(before, { ...before, raw_days: 30 })).toEqual([])
  })
})
