import { describe, expect, it } from 'vitest'

import {
  approach,
  errorFlash,
  moodFor,
  pulseGlow,
  successCurve,
  SUCCESS_MS,
  type EclipsePhase,
} from './phase'

const PHASES: EclipsePhase[] = ['idle', 'focus', 'submitting', 'error', 'success']

describe('moodFor', () => {
  it('quiets the corona while somebody is typing, and strains it while the server decides', () => {
    expect(moodFor('focus').flow).toBeLessThan(moodFor('idle').flow)
    expect(moodFor('focus').reach).toBeLessThan(moodFor('idle').reach)
    expect(moodFor('submitting').flow).toBeGreaterThan(moodFor('idle').flow)
    expect(moodFor('submitting').heat).toBeGreaterThan(moodFor('idle').heat)
  })

  it('leaves the refusal itself to the flash, so an error settles back to the typing mood', () => {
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
    expect(step.flow).toBeGreaterThan(from.flow)
    expect(step.flow).toBeLessThan(to.flow)
  })

  it('arrives after a long frame instead of overshooting it', () => {
    const step = approach(from, to, 10)
    expect(step.flow).toBeCloseTo(to.flow, 5)
    expect(step.heat).toBeCloseTo(to.heat, 5)
  })
})

describe('errorFlash', () => {
  it('is dark before, bright almost at once, and gone within a second', () => {
    expect(errorFlash(-1)).toBe(0)
    expect(errorFlash(0)).toBe(0)
    expect(errorFlash(0.1)).toBeGreaterThan(0.8)
    expect(errorFlash(1)).toBe(0)
  })
})

describe('pulseGlow', () => {
  it('fades a keystroke out in well under a second', () => {
    expect(pulseGlow(-0.1)).toBe(0)
    expect(pulseGlow(0.02)).toBeGreaterThan(0.5)
    expect(pulseGlow(0.7)).toBe(0)
  })
})

describe('successCurve', () => {
  it('flashes the diamond ring before the dark closes in', () => {
    const early = successCurve(0.2)
    expect(early.ring).toBeGreaterThan(early.totality)
    expect(successCurve(0)).toEqual({ ring: 0, totality: 0 })
  })

  it('is fully dark by the time the console is navigated to', () => {
    expect(successCurve(SUCCESS_MS / 1000).totality).toBe(1)
    expect(successCurve(SUCCESS_MS / 1000 + 5).totality).toBe(1)
  })
})
