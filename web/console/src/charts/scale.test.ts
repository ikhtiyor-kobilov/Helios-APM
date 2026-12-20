import { describe, expect, it } from 'vitest'

import { areaPath, bandPath, indexAtFraction, linePath, niceCeiling, readableTicks, ticksTo, xAtTime } from './scale'

/*
 * The chart geometry is pure so the awkward inputs — a flat series, a bucket
 * the API had no data for, a single point — can be asserted rather than
 * squinted at in a browser.
 */

const geometry = { width: 100, height: 50, top: 0, right: 0, bottom: 0, left: 0 }

describe('niceCeiling', () => {
  it('rounds an axis up to a number a person would choose', () => {
    expect(niceCeiling(0.037)).toBe(0.05)
    expect(niceCeiling(23)).toBe(25)
    expect(niceCeiling(1400)).toBe(1500)
  })

  it('gives an empty series an axis instead of a zero-height one', () => {
    expect(niceCeiling(0)).toBeGreaterThan(0)
  })
})

describe('ticksTo', () => {
  it('starts at zero and ends at the ceiling', () => {
    const ticks = ticksTo(100, 4)

    expect(ticks[0]).toBe(0)
    expect(ticks[ticks.length - 1]).toBe(100)
    expect(ticks).toHaveLength(5)
  })
})

describe('linePath', () => {
  it('draws left to right across the plot', () => {
    const path = linePath([0, 5, 10], 10, geometry)

    expect(path).toBe('M0,50 L50,25 L100,0')
  })

  it('breaks the line where a bucket has no data rather than inventing one', () => {
    const path = linePath([10, null, 10], 10, geometry)

    expect(path).toBe('M0,0 M100,0')
  })

  it('is empty when there is nothing to draw', () => {
    expect(linePath([], 10, geometry)).toBe('')
  })

  it('draws a single point as a dot the renderer can still show', () => {
    expect(linePath([5], 10, geometry)).toBe('M0,25')
  })
})

describe('areaPath', () => {
  it('closes the shape down to the baseline', () => {
    expect(areaPath([0, 10], 10, geometry)).toBe('M0,50 L100,0 L100,50 L0,50 Z')
  })
})

describe('bandPath', () => {
  it('runs out along the upper edge and back along the lower one', () => {
    expect(bandPath([0, 0], [10, 10], 10, geometry)).toBe('M0,0 L100,0 L100,50 L0,50 Z')
  })

  it('is empty when the two edges do not line up', () => {
    expect(bandPath([0], [10, 10], 10, geometry)).toBe('')
  })
})

describe('indexAtFraction', () => {
  it('picks the nearest bucket, so a pointer between two snaps to one', () => {
    expect(indexAtFraction(0, 5)).toBe(0)
    expect(indexAtFraction(0.49, 5)).toBe(2)
    expect(indexAtFraction(1, 5)).toBe(4)
  })

  it('clamps a pointer dragged outside the plot', () => {
    expect(indexAtFraction(-2, 5)).toBe(0)
    expect(indexAtFraction(9, 5)).toBe(4)
  })

  it('has no bucket to pick in an empty series', () => {
    expect(indexAtFraction(0.5, 0)).toBe(-1)
  })
})

describe('xAtTime', () => {
  const plot = { width: 720, height: 168, top: 10, right: 14, bottom: 20, left: 52 }
  const from = Date.parse('2026-09-06T14:00:00Z')
  const to = Date.parse('2026-09-06T15:00:00Z')

  it('places a marker by its own clock, not by the nearest bucket', () => {
    const middle = xAtTime(Date.parse('2026-09-06T14:30:00Z'), from, to, plot)
    const left = xAtTime(from, from, to, plot)
    const right = xAtTime(to, from, to, plot)
    expect(left).toBe(52)
    expect(right).toBe(706)
    expect(middle).toBe(379)
  })

  it('draws nothing for a moment outside the window', () => {
    // Clamping it to the edge would say the deploy happened at the edge, which
    // is exactly the claim the reader is trying to check.
    expect(xAtTime(from - 1000, from, to, plot)).toBeNull()
    expect(xAtTime(to + 1000, from, to, plot)).toBeNull()
    expect(xAtTime(Number.NaN, from, to, plot)).toBeNull()
  })
})

describe('readableTicks', () => {
  const perMinute = (value: number) => `${Math.round(value * 60)}/min`

  it('steps by 1, 2 or 5 of a power of ten, four steps when that allows', () => {
    expect(readableTicks(100, String)).toEqual([0, 20, 40, 60, 80, 100])
    expect(readableTicks(50, String)).toEqual([0, 10, 20, 30, 40, 50])
    expect(readableTicks(2, String)).toEqual([0, 0.5, 1, 1.5, 2])
    expect(readableTicks(1.5, String)).toEqual([0, 0.5, 1, 1.5])
  })

  it('drops steps that a coarse unit would print as the same value', () => {
    // 0.25/s, 0.5/s, 0.75/s and 1/s are 15, 30, 45 and 60 a minute, all
    // distinct; a maximum of 1/60 a second rounds every step to 0 or 1/min.
    expect(readableTicks(1, perMinute).map(perMinute)).toEqual(['0/min', '12/min', '24/min', '36/min', '48/min', '60/min'])
    const quiet = readableTicks(1 / 60, perMinute).map(perMinute)
    expect(new Set(quiet).size).toBe(quiet.length)
  })

  it('labels the top alone when even zero and the top read the same', () => {
    expect(readableTicks(0.001, () => '0')).toEqual([0.001])
  })
})
