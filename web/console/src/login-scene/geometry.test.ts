import { describe, expect, it } from 'vitest'

import { coronalLoop, LOOP_SLOTS, sunFor, visibleLimb } from './geometry'

describe('sunFor', () => {
  it('on a desktop, rises from the right and leaves the left half to the form', () => {
    const sun = sunFor(1440, 900)
    const leftmost = sun.x - sun.r
    expect(leftmost).toBeGreaterThan(1440 * 0.45)
    expect(leftmost).toBeLessThan(1440 * 0.65)
    // The disc is larger than the screen is tall: a horizon, not a ball.
    expect(sun.r * 2).toBeGreaterThan(900 * 1.5)
    // The centre is off the right edge, so only a limb is ever seen.
    expect(sun.x).toBeGreaterThan(1440)
  })

  it('on a phone, hangs over the top as a horizon with the form below it', () => {
    const sun = sunFor(390, 844)
    const lowest = sun.y + sun.r
    expect(lowest).toBeGreaterThan(844 * 0.12)
    expect(lowest).toBeLessThan(844 * 0.3)
    expect(sun.y).toBeLessThan(0)
  })

  it('scales with the window rather than jumping', () => {
    const a = sunFor(1440, 900)
    const b = sunFor(1441, 900)
    expect(Math.abs(a.r - b.r)).toBeLessThan(2)
    expect(Math.abs(a.x - b.x)).toBeLessThan(2)
  })
})

describe('visibleLimb', () => {
  it('finds the part of the limb that faces the form on a desktop', () => {
    const [from, to] = visibleLimb(sunFor(1440, 900), 1440, 900)
    const middle = (from + to) / 2
    // GL angles, y up: pointing left is π.
    expect(Math.cos(middle)).toBeLessThan(-0.8)
    expect(to - from).toBeGreaterThan(0.4)
  })

  it('finds the underside of the horizon on a phone', () => {
    const [from, to] = visibleLimb(sunFor(390, 844), 390, 844)
    const middle = (from + to) / 2
    expect(Math.sin(middle)).toBeLessThan(-0.8)
  })

  it('falls back to a sane arc for a sun that is not on screen at all', () => {
    const [from, to] = visibleLimb({ x: -5000, y: -5000, r: 10 }, 1440, 900)
    expect(to).toBeGreaterThan(from)
  })
})

describe('coronalLoop', () => {
  const arc: [number, number] = [2.4, 3.9]

  it('stands on the visible limb, and never outside it', () => {
    for (let slot = 0; slot < LOOP_SLOTS; slot++) {
      for (let t = 0; t < 200; t += 3.3) {
        const loop = coronalLoop(slot, t, arc)
        expect(loop.angle - loop.halfWidth).toBeGreaterThanOrEqual(arc[0] - 1e-9)
        expect(loop.angle + loop.halfWidth).toBeLessThanOrEqual(arc[1] + 1e-9)
      }
    }
  })

  it('rises, glows and fades: bounded, and dark at the turn of each cycle', () => {
    let peak = 0
    for (let t = 0; t < 120; t += 0.25) {
      const { glow, height } = coronalLoop(0, t, arc)
      expect(glow).toBeGreaterThanOrEqual(0)
      expect(glow).toBeLessThanOrEqual(1)
      expect(height).toBeGreaterThan(0)
      peak = Math.max(peak, glow)
    }
    expect(peak).toBeGreaterThan(0.9)
  })

  it('is the same sky for the same moment, and a different loop next cycle', () => {
    expect(coronalLoop(1, 7, arc)).toEqual(coronalLoop(1, 7, arc))
    const angles = new Set<number>()
    for (let t = 0; t < 400; t += 20) angles.add(Math.round(coronalLoop(1, t, arc).angle * 1000))
    expect(angles.size).toBeGreaterThan(3)
  })
})
