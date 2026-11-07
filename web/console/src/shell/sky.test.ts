import { describe, expect, it } from 'vitest'

import { moonLight, moonPhase, placeForZone, skyPhase, sunAt } from './sky'
import type { Place } from './sky'

const TASHKENT: Place = { lat: 41.3, lon: 69.3 }
const SYDNEY: Place = { lat: -33.9, lon: 151.2 }

/** A wall clock in Tashkent, which is UTC+5 all year. */
const tashkent = (month: number, day: number, hours: number, minutes = 0) =>
  new Date(Date.UTC(2026, month, day, hours - 5, minutes))

/** The local minute the sun first drops below the horizon that afternoon. */
function sunsetMinutes(month: number, day: number): number {
  for (let minute = 12 * 60; minute < 24 * 60; minute++) {
    if (sunAt(tashkent(month, day, 0, minute), TASHKENT).elevation < -0.83) return minute
  }
  throw new Error('no sunset')
}

describe('the sun', () => {
  /* Worked out by hand from the sunrise equation, cos H = (sin(-0.83°) - sin φ
     sin δ) / (cos φ cos δ), at the solstices: 16:57 and 20:00 in Tashkent. */
  it('sets when the sunrise equation says it does', () => {
    expect(Math.abs(sunsetMinutes(11, 21) - (16 * 60 + 57))).toBeLessThan(6)
    expect(Math.abs(sunsetMinutes(5, 21) - 20 * 60)).toBeLessThan(6)
  })

  it('stands at the height the date allows at noon', () => {
    const noon = sunAt(tashkent(5, 21, 12, 25), TASHKENT).elevation
    expect(Math.abs(noon - (90 - 41.3 + 23.44))).toBeLessThan(1)
  })

  it('is high in the southern summer when the north is in winter', () => {
    const noon = new Date(Date.UTC(2026, 11, 21, 2))
    expect(sunAt(noon, SYDNEY).elevation).toBeGreaterThan(70)
  })

  it('knows morning from afternoon', () => {
    expect(sunAt(tashkent(9, 16, 9), TASHKENT).rising).toBe(true)
    expect(sunAt(tashkent(9, 16, 16), TASHKENT).rising).toBe(false)
  })
})

describe('the phases', () => {
  it('reads day and night off the sun', () => {
    expect(skyPhase(tashkent(9, 16, 12), TASHKENT)).toBe('day')
    expect(skyPhase(tashkent(9, 16, 23), TASHKENT)).toBe('night')
  })

  it('has twilight on either side, named by which way the sun is going', () => {
    expect(skyPhase(tashkent(9, 16, 6, 40), TASHKENT)).toBe('dawn')
    expect(skyPhase(tashkent(9, 16, 17, 55), TASHKENT)).toBe('dusk')
  })

  /* The reason fixed hours went: the same clock, two different skies. */
  it('moves with the year', () => {
    const six = (month: number) => skyPhase(tashkent(month, 21, 18, 30), TASHKENT)
    expect(six(11)).toBe('night')
    expect(six(5)).toBe('day')
  })
})

describe('the place', () => {
  it('is the city for a zone it knows', () => {
    expect(placeForZone('Asia/Tashkent', 5)).toEqual(TASHKENT)
  })

  it('is the region and the offset for one it does not', () => {
    expect(placeForZone('Europe/Vilnius', 2)).toEqual({ lat: 50, lon: 30 })
    expect(placeForZone('Australia/Perth', 8)).toEqual({ lat: -30, lon: 120 })
  })

  it('still answers for a zone with no region', () => {
    expect(placeForZone('UTC', 0)).toEqual({ lat: 35, lon: 0 })
  })
})

describe('the moon', () => {
  it('is new and full on the dates it was', () => {
    // 2026-02-17 new, 2026-03-03 full.
    const fromNew = moonPhase(new Date(Date.UTC(2026, 1, 17, 12)))
    expect(Math.min(fromNew, 1 - fromNew)).toBeLessThan(0.03)
    expect(Math.abs(moonPhase(new Date(Date.UTC(2026, 2, 3, 12))) - 0.5)).toBeLessThan(0.03)
  })

  it('is lit as far as it is through its cycle', () => {
    expect(moonLight(0)).toBeCloseTo(0)
    expect(moonLight(0.5)).toBeCloseTo(1)
    expect(moonLight(0.25)).toBeCloseTo(0.5)
  })
})
