import { describe, expect, it } from 'vitest'

import { formatBand, heatColor, heatIntensity, legendStops } from './heat'

describe('heatIntensity', () => {
  it('is zero for an empty cell and one for the busiest', () => {
    expect(heatIntensity(0, 900)).toBe(0)
    expect(heatIntensity(900, 900)).toBe(1)
  })

  it('is log scaled, so the quiet cells stay visible beside a busy one', () => {
    // On a linear scale a cell with ten samples beside one with ten thousand
    // would be 0.001 — the same shade as empty.
    const quiet = heatIntensity(10, 10_000)
    expect(quiet).toBeGreaterThan(0.2)
    expect(quiet).toBeLessThan(heatIntensity(1000, 10_000))
  })

  it('never returns a negative or a value past one', () => {
    expect(heatIntensity(-5, 10)).toBe(0)
    expect(heatIntensity(20, 10)).toBe(1)
    expect(heatIntensity(5, 0)).toBe(0)
  })
})

describe('heatColor', () => {
  it('leaves an empty cell transparent rather than tinted', () => {
    expect(heatColor(0, 100)).toBe('transparent')
  })

  it('keeps a single sample visible', () => {
    const alpha = Number(/\/ ([\d.]+)\)/.exec(heatColor(1, 10_000))?.[1])
    expect(alpha).toBeGreaterThan(0.1)
  })

  it('shifts hue toward the error colour as failures take over the cell', () => {
    const calm = Number(/hsl\((\d+)/.exec(heatColor(50, 100, 0))?.[1])
    const half = Number(/hsl\((\d+)/.exec(heatColor(50, 100, 0.5))?.[1])
    const failing = Number(/hsl\((\d+)/.exec(heatColor(50, 100, 1))?.[1])

    expect(calm).toBeLessThan(half)
    expect(half).toBeLessThan(failing)
  })

  it('clamps an error ratio outside zero to one', () => {
    expect(heatColor(50, 100, 5)).toBe(heatColor(50, 100, 1))
    expect(heatColor(50, 100, -2)).toBe(heatColor(50, 100, 0))
  })
})

describe('formatBand', () => {
  it('reads as a range in the units the rest of the console uses', () => {
    expect(formatBand(1_000_000, 3_162_278)).toBe('1 ms – 3.16 ms')
  })
})

describe('legendStops', () => {
  it('has nothing to calibrate against on an empty heatmap', () => {
    expect(legendStops(0)).toEqual([])
  })

  it('ends at the busiest cell and never repeats a count', () => {
    const stops = legendStops(1000)
    expect(stops.at(-1)).toBe(1000)
    expect(new Set(stops).size).toBe(stops.length)

    // Three samples cannot produce four distinct stops, and four identical
    // swatches would be a legend that explains nothing.
    expect(legendStops(3).length).toBeLessThanOrEqual(3)
  })
})
