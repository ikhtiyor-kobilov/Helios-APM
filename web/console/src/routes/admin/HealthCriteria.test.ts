import { describe, expect, it } from 'vitest'

import { canBeRelative, unitOf } from './HealthCriteria'

describe('health rule units', () => {
  it('types a latency in milliseconds and stores nanoseconds', () => {
    const unit = unitOf({ metric: 'latency_p95' })
    expect(unit.label).toBe('ms')
    expect(unit.toStored(250)).toBe(250e6)
  })

  it('types a share as a percentage and stores a fraction', () => {
    expect(unitOf({ metric: 'stalled_share' }).toStored(5)).toBe(0.05)
  })

  it('types a relative condition as a multiple, whatever the metric', () => {
    expect(unitOf({ metric: 'latency_p95', relative: true }).label).toBe('×')
  })

  it('does not offer relative on a share that is already relative to a baseline', () => {
    expect(canBeRelative('slow_share')).toBe(false)
    expect(canBeRelative('error_rate')).toBe(true)
  })
})
