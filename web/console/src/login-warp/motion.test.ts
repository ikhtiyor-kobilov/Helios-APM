import { describe, expect, it } from 'vitest'

import {
  approach,
  errorTint,
  jumpCurve,
  moodFor,
  OPEN_S,
  openCurve,
  PULSE_S,
  pulseRing,
  SUCCESS_MS,
} from './motion'

describe('moods', () => {
  it('slows down while somebody types and spools up while the server answers', () => {
    expect(moodFor('focus').speed).toBeLessThan(moodFor('idle').speed)
    expect(moodFor('submitting').speed).toBeGreaterThan(moodFor('idle').speed)
  })

  it('goes back to the typing mood after a refusal, because typing is next', () => {
    expect(moodFor('error')).toEqual(moodFor('focus'))
  })

  it('eases without overshooting, however long the frame', () => {
    const from = moodFor('idle')
    const to = moodFor('submitting')
    const after = approach(from, to, 60)
    expect(after.speed).toBeCloseTo(to.speed)
    expect(after.speed).toBeLessThanOrEqual(to.speed)
    const step = approach(from, to, 0.016)
    expect(step.speed).toBeGreaterThan(from.speed)
    expect(step.speed).toBeLessThan(to.speed)
  })

  it('ignores a negative frame (a clock that went backwards)', () => {
    const from = moodFor('idle')
    expect(approach(from, moodFor('submitting'), -1)).toEqual(from)
  })
})

describe('events', () => {
  it('opens from black and settles', () => {
    expect(openCurve(0)).toBe(0)
    expect(openCurve(OPEN_S / 2)).toBeGreaterThan(0.5)
    expect(openCurve(OPEN_S)).toBe(1)
    expect(openCurve(OPEN_S * 3)).toBe(1)
  })

  it('reddens fast on a refusal, then lets go', () => {
    expect(errorTint(0)).toBe(0)
    expect(errorTint(0.15)).toBeCloseTo(1)
    expect(errorTint(1)).toBeLessThan(1)
    expect(errorTint(1.7)).toBe(0)
  })

  it('sends a keystroke ring outward, faster as it comes, and lets it die', () => {
    const early = pulseRing(0.2)
    const late = pulseRing(0.8)
    expect(late.radius).toBeGreaterThan(early.radius)
    expect(late.radius - pulseRing(0.7).radius).toBeGreaterThan(early.radius - pulseRing(0.1).radius)
    expect(pulseRing(PULSE_S)).toEqual({ radius: 0, glow: 0 })
    expect(pulseRing(-0.1)).toEqual({ radius: 0, glow: 0 })
  })

  it('stretches, flashes and fades out within the success window', () => {
    const end = SUCCESS_MS / 1000
    expect(jumpCurve(0)).toEqual({ stretch: 0, flash: 0, fade: 0 })
    // A jump that never started: the scene's clock difference is Infinity.
    expect(jumpCurve(Infinity)).toEqual({ stretch: 0, flash: 0, fade: 0 })
    expect(jumpCurve(NaN)).toEqual({ stretch: 0, flash: 0, fade: 0 })
    const middle = jumpCurve(end * 0.4)
    expect(middle.stretch).toBeGreaterThan(0)
    expect(middle.fade).toBe(0)
    const last = jumpCurve(end)
    expect(last.stretch).toBe(1)
    expect(last.flash).toBe(1)
    expect(last.fade).toBe(1)
  })
})
