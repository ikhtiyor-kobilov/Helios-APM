import { describe, expect, it } from 'vitest'

import { isThemeChoice, skyBufferSize, skyHour, starField, sunElevation, sunPosition, themeFor } from './skyclock'

const at = (hours: number, minutes = 0) => new Date(2026, 9, 16, hours, minutes)

describe('the theme', () => {
  it('is light only in the day phase when left to the clock', () => {
    expect(themeFor('auto', at(12))).toBe('day')
    expect(themeFor('auto', at(7))).toBe('day')
    expect(themeFor('auto', at(6))).toBe('night')
    expect(themeFor('auto', at(18, 30))).toBe('night')
    expect(themeFor('auto', at(2))).toBe('night')
  })

  it('is what the reader chose when they chose', () => {
    expect(themeFor('day', at(2))).toBe('day')
    expect(themeFor('night', at(12))).toBe('night')
  })

  it('accepts only the three choices from storage', () => {
    expect(isThemeChoice('auto')).toBe(true)
    expect(isThemeChoice('night')).toBe(true)
    expect(isThemeChoice('dark')).toBe(false)
    expect(isThemeChoice(null)).toBe(false)
  })
})

describe('the hour the sky is drawn at', () => {
  it('is the clock when the choice agrees with it', () => {
    expect(skyHour('auto', at(23, 30))).toBe(23.5)
    expect(skyHour('day', at(13))).toBe(13)
    expect(skyHour('night', at(1))).toBe(1)
  })

  it('is pinned when a forced theme disagrees with the clock', () => {
    expect(skyHour('day', at(23))).toBe(10.5)
    expect(skyHour('night', at(12))).toBe(0.5)
  })
})

describe('the sun', () => {
  it('rises at six, stands highest at noon and is lowest at midnight', () => {
    expect(sunElevation(6)).toBeCloseTo(0)
    expect(sunElevation(12)).toBeCloseTo(1)
    expect(sunElevation(18)).toBeCloseTo(0)
    expect(sunElevation(0)).toBeCloseTo(-1)
  })

  it('crosses the screen from east to west', () => {
    const morning = sunPosition(8)
    const noon = sunPosition(12)
    const evening = sunPosition(17)
    expect(morning.x).toBeLessThan(noon.x)
    expect(noon.x).toBeLessThan(evening.x)
    expect(noon.y).toBeGreaterThan(morning.y)
  })

  it('stays on the side it set on through the evening', () => {
    expect(sunPosition(20).x).toBeGreaterThan(0.85)
  })
})

describe('the sky buffer', () => {
  it('holds a large screen to the budget', () => {
    const { width, height } = skyBufferSize(3840, 2160)
    expect(width * height).toBeLessThanOrEqual(241_000)
    expect(width / height).toBeCloseTo(3840 / 2160, 1)
  })

  it('draws a small window at full size', () => {
    expect(skyBufferSize(400, 300)).toEqual({ width: 400, height: 300 })
  })

  it('never asks for an empty buffer', () => {
    expect(skyBufferSize(0, 0)).toEqual({ width: 1, height: 1 })
  })
})

describe('the stars', () => {
  it('are the same field on every reload', () => {
    expect(starField(800, 600)).toEqual(starField(800, 600))
  })

  it('scale with the screen and stay on it', () => {
    const stars = starField(1920, 1080)
    expect(stars.length).toBeGreaterThan(350)
    expect(stars.length).toBeLessThan(550)
    for (const star of stars) {
      expect(star.x).toBeGreaterThanOrEqual(0)
      expect(star.x).toBeLessThanOrEqual(1920)
      expect(star.y).toBeGreaterThanOrEqual(0)
      expect(star.y).toBeLessThanOrEqual(1080)
    }
  })

  it('are mostly faint, with a few bright ones that twinkle', () => {
    const stars = starField(1920, 1080)
    const bright = stars.filter((star) => star.bright).length
    expect(bright).toBeGreaterThan(0)
    expect(bright / stars.length).toBeLessThan(0.3)
  })
})
