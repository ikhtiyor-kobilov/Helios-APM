import { describe, expect, it } from 'vitest'

import {
  DEFAULT_RANGE_ID,
  RANGE_PRESETS,
  rangeById,
  refreshById,
  resolveRange,
  absoluteRange,
  stepFor,
  shiftRange,
  fromLocalInput,
  toLocalInput,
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

describe('absoluteRange', () => {
  it('holds its instants and never moves with the clock', () => {
    const range = absoluteRange('2026-10-13T02:10:00Z', '2026-10-13T02:40:00Z')!
    expect(range.seconds).toBe(1800)
    expect(resolveRange(range, new Date('2030-01-01T00:00:00Z'))).toEqual({
      from: '2026-10-13T02:10:00.000Z',
      to: '2026-10-13T02:40:00.000Z',
    })
  })

  it('refuses a pair the API would refuse', () => {
    expect(absoluteRange('2026-10-13T02:40:00Z', '2026-10-13T02:10:00Z')).toBeNull()
    expect(absoluteRange('2026-10-13T02:10:00Z', '2026-10-13T02:10:30Z')).toBeNull()
    expect(absoluteRange('2026-10-01T00:00:00Z', '2026-10-13T00:00:00Z')).toBeNull()
    expect(absoluteRange('yesterday', '2026-10-13T00:00:00Z')).toBeNull()
    expect(absoluteRange(null, '2026-10-13T00:00:00Z')).toBeNull()
  })

  it('gets an id that changes with the instants, so every page refetches', () => {
    const a = absoluteRange('2026-10-13T02:10:00Z', '2026-10-13T02:40:00Z')!
    const b = absoluteRange('2026-10-13T02:10:00Z', '2026-10-13T02:50:00Z')!
    expect(a.id).not.toBe(b.id)
  })
})

describe('stepFor', () => {
  it('keeps a series at about 120 buckets or fewer', () => {
    expect(stepFor(15 * 60)).toBe('10s')
    expect(stepFor(3600)).toBe('30s')
    expect(stepFor(24 * 3600)).toBe('15m')
    expect(stepFor(7 * 24 * 3600)).toBe('3h')
  })
})

describe('shiftRange', () => {
  it('moves both ends back by the offset', () => {
    expect(shiftRange({ from: '2026-10-13T12:00:00.000Z', to: '2026-10-13T13:00:00.000Z' }, 86400)).toEqual({
      from: '2026-10-12T12:00:00.000Z',
      to: '2026-10-12T13:00:00.000Z',
    })
  })
})

describe('local datetime inputs', () => {
  it('round-trips to the minute', () => {
    const iso = '2026-10-13T02:10:00.000Z'
    expect(fromLocalInput(toLocalInput(iso))).toBe(iso)
    expect(fromLocalInput('')).toBeNull()
  })
})
