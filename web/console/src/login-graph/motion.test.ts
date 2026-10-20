import { describe, expect, it } from 'vitest'

import {
  approach,
  arrival,
  FAIL,
  FAIL_GLSL,
  failureLength,
  moodFor,
  qualityFor,
  redness,
  ring,
  routeSwell,
  successCurve,
  SUCCESS_MS,
} from './motion'

describe('moods', () => {
  it('eases towards a phase without overshooting, whatever the frame length', () => {
    const idle = moodFor('idle')
    const busy = moodFor('submitting')
    const step = approach(idle, busy, 0.016)
    expect(step.speed).toBeGreaterThan(idle.speed)
    expect(step.speed).toBeLessThan(busy.speed)
    // A tab back from the background with a ten-second frame lands, not past.
    expect(approach(idle, busy, 10).speed).toBeCloseTo(busy.speed, 5)
    expect(approach(idle, busy, -1)).toEqual(idle)
  })

  it('quietens the graph while somebody types', () => {
    expect(moodFor('focus').speed).toBeLessThan(moodFor('idle').speed)
    expect(moodFor('focus').glow).toBeLessThan(moodFor('idle').glow)
  })
})

describe('failure', () => {
  it('reaches each hop later than the one before it', () => {
    expect(arrival(0)).toBe(0)
    expect(arrival(1)).toBeCloseTo(FAIL.lead + FAIL.hop)
    expect(arrival(2) - arrival(1)).toBeCloseTo(FAIL.hop)
  })

  it('flashes the origin first, the callers dimmer and later, and lets all of them recover', () => {
    expect(redness(0, 0)).toBe(0)
    expect(redness(0, FAIL.attack)).toBe(1)
    expect(redness(1, FAIL.attack)).toBe(0)
    expect(redness(1, arrival(1) + FAIL.attack)).toBeCloseTo(FAIL.dependentPeak)
    const end = failureLength(3)
    for (const hop of [0, 1, 2, 3]) expect(redness(hop, end)).toBe(0)
    expect(redness(-1, 1)).toBe(0)
  })

  it('writes the same constants into the shader', () => {
    for (const value of Object.values(FAIL)) expect(FAIL_GLSL).toContain(value.toFixed(4))
  })

  it('sends a ring out that slows as it spreads and is gone in under two seconds', () => {
    const early = ring(0.2)
    const late = ring(1.2)
    expect(late.radius).toBeGreaterThan(early.radius)
    expect(ring(0.4).radius - ring(0.2).radius).toBeGreaterThan(ring(1.4).radius - ring(1.2).radius)
    expect(ring(1.6)).toEqual({ radius: 0, glow: 0 })
  })
})

describe('golden routes', () => {
  it('glow steadily and swell now and then, never dark and never past full', () => {
    const samples = Array.from({ length: 400 }, (_, i) => routeSwell(i * 0.1, 0))
    expect(Math.min(...samples)).toBeCloseTo(0.42)
    expect(Math.max(...samples)).toBeGreaterThan(0.95)
    expect(Math.max(...samples)).toBeLessThanOrEqual(1)
  })
})

describe('success', () => {
  it('reads "not started" as nothing, not as a faded screen', () => {
    expect(successCurve(-Infinity)).toEqual({ flood: 0, fade: 0 })
    expect(successCurve(Number.NaN)).toEqual({ flood: 0, fade: 0 })
  })

  it('floods, then fades to dark by the time the console is navigated to', () => {
    const end = SUCCESS_MS / 1000
    expect(successCurve(end * 0.5).flood).toBe(1)
    expect(successCurve(end * 0.5).fade).toBe(0)
    expect(successCurve(end).fade).toBe(1)
  })
})

describe('qualityFor', () => {
  it('gives a low-end machine the CSS picture', () => {
    expect(qualityFor(1440, 2, 8)).toBeNull()
    expect(qualityFor(1440, 8, 2)).toBeNull()
  })

  it('draws less on a smaller screen', () => {
    const wide = qualityFor(1440, 8, 8)!
    const tablet = qualityFor(800, 8, 8)!
    const phone = qualityFor(390, 8, undefined)!
    expect(tablet.services).toBeLessThan(wide.services)
    expect(phone.traffic).toBeLessThan(tablet.traffic)
    expect(phone.dust).toBeLessThan(wide.dust)
  })
})
