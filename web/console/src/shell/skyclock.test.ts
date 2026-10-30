import { describe, expect, it } from 'vitest'

import { isThemeChoice, themeFor } from './skyclock'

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
