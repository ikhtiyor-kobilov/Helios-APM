import { describe, expect, it } from 'vitest'

import { deployWindows } from './compareWindows'

describe('deployWindows', () => {
  it('takes the half hour on each side of an old deploy', () => {
    const w = deployWindows('2026-12-12T10:00:00Z', new Date('2026-12-12T12:00:00Z'))
    expect(w.before).toEqual({ from: '2026-12-12T09:30:00.000Z', to: '2026-12-12T10:00:00.000Z' })
    expect(w.after).toEqual({ from: '2026-12-12T10:00:00.000Z', to: '2026-12-12T10:30:00.000Z' })
    expect(w.ready).toBe(true)
  })

  it('cuts the after window at now, and is not ready under five minutes', () => {
    const w = deployWindows('2026-12-12T10:00:00Z', new Date('2026-12-12T10:03:00Z'))
    expect(w.after.to).toBe('2026-12-12T10:03:00.000Z')
    expect(w.afterMs).toBe(180_000)
    expect(w.ready).toBe(false)
    expect(deployWindows('2026-12-12T10:00:00Z', new Date('2026-12-12T10:12:00Z')).ready).toBe(true)
  })
})
