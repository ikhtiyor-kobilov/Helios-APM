import { afterEach, describe, expect, it } from 'vitest'

import { sameDay, setClock, timeOf, zonedDay } from './clock'

/*
 * The account's hour cycle and zone, through what a reader sees: 24 hours by
 * default, AM/PM when asked, and a day that turns over at UTC midnight when
 * the zone is UTC.
 */

afterEach(() => setClock({}))

const at = new Date(Date.UTC(2026, 11, 13, 23, 30, 5))

describe('clock', () => {
  it('writes a 24-hour time unless the account asks for AM/PM', () => {
    setClock({ timeZone: 'utc' })
    expect(timeOf(at)).toMatch(/23:30/)
    expect(timeOf(at, true)).toMatch(/23:30:05/)
    setClock({ timeZone: 'utc', hourCycle: 'h12' })
    expect(timeOf(at)).toMatch(/11:30/)
    expect(timeOf(at)).toMatch(/PM/i)
  })

  it('cuts the day at UTC midnight in the UTC zone', () => {
    setClock({ timeZone: 'utc' })
    expect(zonedDay(at)).toEqual({ year: 2026, month: 11, day: 13, weekday: 0 })
    expect(sameDay(at, new Date(Date.UTC(2026, 11, 14, 0, 10)))).toBe(false)
    expect(sameDay(at, new Date(Date.UTC(2026, 11, 13, 0, 10)))).toBe(true)
  })

  it('uses the browser zone by default', () => {
    expect(zonedDay(at).day).toBe(at.getDate())
  })
})
