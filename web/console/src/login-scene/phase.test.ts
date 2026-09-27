import { describe, expect, it } from 'vitest'

import {
  approach,
  errorTint,
  flareCurve,
  moodFor,
  riseCurve,
  RISE_S,
  successCurve,
  SUCCESS_MS,
  type SolarPhase,
} from './phase'

const PHASES: SolarPhase[] = ['idle', 'focus', 'submitting', 'error', 'success']

describe('moodFor', () => {
  it('quiets the sun while somebody is typing, and stirs it while the server decides', () => {
    expect(moodFor('focus').boil).toBeLessThan(moodFor('idle').boil)
    expect(moodFor('focus').activity).toBeLessThan(moodFor('idle').activity)
    expect(moodFor('submitting').boil).toBeGreaterThan(moodFor('idle').boil)
    expect(moodFor('submitting').activity).toBeGreaterThan(moodFor('idle').activity)
    expect(moodFor('submitting').heat).toBeGreaterThan(moodFor('idle').heat)
  })

  it('leaves the refusal itself to the tint, so an error settles back to the typing mood', () => {
    expect(moodFor('error')).toEqual(moodFor('focus'))
  })

  it('gives every phase finite, positive numbers a shader can take', () => {
    for (const phase of PHASES) {
      for (const value of Object.values(moodFor(phase))) {
        expect(Number.isFinite(value)).toBe(true)
        expect(value).toBeGreaterThan(0)
      }
    }
  })
})

describe('approach', () => {
  const from = moodFor('idle')
  const to = moodFor('submitting')

  it('does not move without time passing', () => {
    expect(approach(from, to, 0)).toEqual(from)
  })

  it('moves part of the way, never past the target', () => {
    const step = approach(from, to, 0.05)
    expect(step.boil).toBeGreaterThan(from.boil)
    expect(step.boil).toBeLessThan(to.boil)
  })

  it('arrives after a long frame instead of overshooting it', () => {
    const step = approach(from, to, 10)
    expect(step.boil).toBeCloseTo(to.boil, 5)
    expect(step.heat).toBeCloseTo(to.heat, 5)
  })
})

describe('riseCurve', () => {
  it('brings the sun up from nothing once, and then stays up', () => {
    expect(riseCurve(0)).toBe(0)
    expect(riseCurve(RISE_S / 2)).toBeGreaterThan(0.5)
    expect(riseCurve(RISE_S)).toBe(1)
    expect(riseCurve(RISE_S * 10)).toBe(1)
  })
})

describe('errorTint', () => {
  it('reddens quickly, lingers long enough to be seen, and is gone in under two seconds', () => {
    expect(errorTint(-1)).toBe(0)
    expect(errorTint(0)).toBe(0)
    expect(errorTint(0.2)).toBeGreaterThan(0.8)
    expect(errorTint(0.6)).toBeGreaterThan(0.5)
    expect(errorTint(2)).toBe(0)
  })
})

describe('flareCurve', () => {
  it('lifts a keystroke flare off the limb and lets it fall back within a second', () => {
    expect(flareCurve(-0.1).glow).toBe(0)
    expect(flareCurve(0.08).glow).toBeGreaterThan(0.5)
    expect(flareCurve(0.4).lift).toBeGreaterThan(flareCurve(0.1).lift)
    expect(flareCurve(1).glow).toBe(0)
  })
})

describe('successCurve', () => {
  it('dives into the surface before the dark closes in', () => {
    const early = successCurve(0.4)
    expect(early.dive).toBeGreaterThan(early.dark)
    expect(successCurve(0)).toEqual({ dive: 0, dark: 0 })
  })

  it('is fully dark by the time the console is navigated to', () => {
    expect(successCurve(SUCCESS_MS / 1000).dark).toBe(1)
    expect(successCurve(SUCCESS_MS / 1000 + 5).dark).toBe(1)
    expect(successCurve(SUCCESS_MS / 1000).dive).toBe(1)
  })
})
