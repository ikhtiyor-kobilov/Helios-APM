import { describe, expect, it } from 'vitest'

import { msUntilNextPhase, skyPhase } from './sky'

const at = (hours: number, minutes = 0, seconds = 0, ms = 0) =>
  new Date(2026, 8, 16, hours, minutes, seconds, ms)

describe('the sky over the console', () => {
  it('is day between the end of dawn and the start of dusk', () => {
    expect(skyPhase(at(7))).toBe('day')
    expect(skyPhase(at(12))).toBe('day')
    expect(skyPhase(at(17, 59))).toBe('day')
  })

  it('is night from the end of dusk until dawn', () => {
    expect(skyPhase(at(20))).toBe('night')
    expect(skyPhase(at(23, 30))).toBe('night')
    expect(skyPhase(at(0))).toBe('night')
    expect(skyPhase(at(4, 59))).toBe('night')
  })

  it('has the two hours on either side of them', () => {
    expect(skyPhase(at(5))).toBe('dawn')
    expect(skyPhase(at(6, 59))).toBe('dawn')
    expect(skyPhase(at(18))).toBe('dusk')
    expect(skyPhase(at(19, 59))).toBe('dusk')
  })

  it('waits exactly until the phase it is in ends', () => {
    expect(msUntilNextPhase(at(12))).toBe(6 * 3600_000)
    expect(msUntilNextPhase(at(4, 59, 59, 500))).toBe(500)
    expect(msUntilNextPhase(at(18, 30))).toBe(90 * 60_000)
  })

  it('crosses midnight rather than waiting a negative night', () => {
    expect(msUntilNextPhase(at(23))).toBe(6 * 3600_000)
    expect(msUntilNextPhase(at(2))).toBe(3 * 3600_000)
  })

  /* A timer of zero would fire immediately, recompute the same instant and
     fire again: standing exactly on a boundary has to mean the whole of the
     phase that is starting, not none of it. */
  it('never returns a timer that would spin', () => {
    for (const hour of [0, 5, 7, 12, 18, 20, 23]) {
      expect(msUntilNextPhase(at(hour))).toBeGreaterThan(0)
    }
  })
})
