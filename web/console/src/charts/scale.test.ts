import { describe, expect, it } from 'vitest'

import { areaPath, bandPath, indexAtFraction, linePath, niceCeiling, ticksTo } from './scale'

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
