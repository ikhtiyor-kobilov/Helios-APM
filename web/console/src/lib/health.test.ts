import { describe, expect, it } from 'vitest'

import { HEALTH_RANK, HEALTH_RGB, edgeHealthOf, healthOf } from './health'

describe('healthOf', () => {
  it('does not call an idle service healthy', () => {
    expect(healthOf({ calls: 0, error_rate: 0 })).toBe('idle')
  })

  it('escalates with the error rate', () => {
    expect(healthOf({ calls: 100, error_rate: 0 })).toBe('ok')
    expect(healthOf({ calls: 100, error_rate: 0.02 })).toBe('warn')
    expect(healthOf({ calls: 100, error_rate: 0.07 })).toBe('error')
    expect(healthOf({ calls: 100, error_rate: 0.4 })).toBe('critical')
  })

  it('takes the level at its boundary, not past it', () => {
    expect(healthOf({ calls: 100, error_rate: 0.01 })).toBe('warn')
    expect(healthOf({ calls: 100, error_rate: 0.05 })).toBe('error')
    expect(healthOf({ calls: 100, error_rate: 0.2 })).toBe('critical')
  })
})

describe('health metadata', () => {
  it('ranks worse states higher so a sort puts them on top', () => {
    expect(HEALTH_RANK.critical).toBeGreaterThan(HEALTH_RANK.error)
    expect(HEALTH_RANK.error).toBeGreaterThan(HEALTH_RANK.warn)
    expect(HEALTH_RANK.warn).toBeGreaterThan(HEALTH_RANK.ok)
    expect(HEALTH_RANK.ok).toBeGreaterThan(HEALTH_RANK.idle)
  })

  it('gives the map a colour for every level', () => {
    for (const level of ['ok', 'warn', 'error', 'critical', 'idle'] as const) {
      const rgb = HEALTH_RGB[level]
      expect(rgb).toHaveLength(3)
      for (const channel of rgb) {
        expect(channel).toBeGreaterThanOrEqual(0)
        expect(channel).toBeLessThanOrEqual(1)
      }
    }
  })
})

describe('edgeHealthOf', () => {
  it('is idle when nothing was called', () => {
    expect(edgeHealthOf({ calls: 0, error_rate: 0, timeout_rate: 0 })).toBe('idle')
  })

  it('grades an edge on its error rate like any other rollup', () => {
    expect(edgeHealthOf({ calls: 100, error_rate: 0, timeout_rate: 0 })).toBe('ok')
    expect(edgeHealthOf({ calls: 100, error_rate: 0.02, timeout_rate: 0 })).toBe('warn')
    expect(edgeHealthOf({ calls: 100, error_rate: 0.06, timeout_rate: 0 })).toBe('error')
    expect(edgeHealthOf({ calls: 100, error_rate: 0.3, timeout_rate: 0 })).toBe('critical')
  })

  it('counts a timeout for twice what an error counts for', () => {
    // A call that failed immediately released its connection; one that timed
    // out held it for the caller's whole budget first, and that is what
    // exhausts a pool. The API grades edges the same way.
    expect(edgeHealthOf({ calls: 100, error_rate: 0, timeout_rate: 0.03 })).toBe('error')
    expect(edgeHealthOf({ calls: 100, error_rate: 0.01, timeout_rate: 0.11 })).toBe('critical')
  })
})
