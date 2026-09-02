import { describe, expect, it } from 'vitest'

import {
  DEFAULT_RANGE_ID,
  RANGE_PRESETS,
  rangeById,
  refreshById,
  resolveRange,
} from './timeRange'

describe('rangeById', () => {
  it('resolves a known preset', () => {
    expect(rangeById('1h').seconds).toBe(3600)
  })

  it('falls back rather than failing on a shared link with a bad range', () => {
    expect(rangeById('not-a-range').id).toBe(DEFAULT_RANGE_ID)
    expect(rangeById(null).id).toBe(DEFAULT_RANGE_ID)
  })
})

describe('resolveRange', () => {
  it('ends at the clock and starts one window earlier', () => {
    const now = new Date('2026-08-31T12:00:00.000Z')
    const { from, to } = resolveRange(rangeById('15m'), now)

    expect(to).toBe('2026-08-31T12:00:00.000Z')
    expect(from).toBe('2026-08-31T11:45:00.000Z')
  })

  it('produces a window of exactly the preset width', () => {
    const now = new Date('2026-08-31T12:00:00.750Z')
    for (const preset of RANGE_PRESETS) {
      const { from, to } = resolveRange(preset, now)
      expect(Date.parse(to) - Date.parse(from)).toBe(preset.seconds * 1000)
    }
  })
})

describe('refreshById', () => {
  it('treats off as a real choice', () => {
    expect(refreshById('off').ms).toBe(0)
  })

  it('falls back for an unknown value', () => {
    expect(refreshById('17s').ms).toBeGreaterThan(0)
  })
})
