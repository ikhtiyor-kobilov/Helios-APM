import { describe, expect, it } from 'vitest'

import { bezier, isErrorDot, particlePlan, phaseOf, planAll, tangent } from './particles'
import type { Curve } from './layout'

const edge = (calls_per_sec: number, p50ms = 10, error_rate = 0, timeout_rate = 0) => ({
  calls: calls_per_sec * 60,
  calls_per_sec,
  error_rate,
  timeout_rate,
  latency: { p50_ns: p50ms * 1e6, p95_ns: 0, p99_ns: 0 },
})

describe('particlePlan', () => {
  it('draws nothing on a line that carried nothing', () => {
    expect(particlePlan(edge(0), 100).count).toBe(0)
  })

  it('gives the busier line more dots, and the quiet one at least one', () => {
    const busy = particlePlan(edge(1000), 1000)
    const quiet = particlePlan(edge(0.01), 1000)
    expect(busy.count).toBeGreaterThan(quiet.count)
    expect(quiet.count).toBeGreaterThanOrEqual(1)
  })

  it('moves a slow call slower than a quick one', () => {
    expect(particlePlan(edge(10, 2000), 10).speed).toBeLessThan(particlePlan(edge(10, 2), 10).speed)
  })

  it('counts a timeout twice, as edge health does', () => {
    expect(particlePlan(edge(10, 10, 0.1, 0.1), 10).errorShare).toBeCloseTo(0.3)
  })
})

describe('planAll', () => {
  it('fits a big estate into the budget without dropping a line', () => {
    const plans = planAll(Array.from({ length: 5000 }, (_, i) => edge(1 + i)), 6000)
    expect(plans.reduce((s, p) => s + p.count, 0)).toBeLessThanOrEqual(6000 + 5000)
    expect(plans.every((p) => p.count >= 1)).toBe(true)
  })
})

describe('curves', () => {
  const c: Curve = [0, 0, 50, 0, 50, 100, 100, 100]
  it('starts and ends on the endpoints', () => {
    expect(bezier(c, 0)).toEqual([0, 0])
    expect(bezier(c, 1)).toEqual([100, 100])
  })
  it('leaves the caller heading right', () => {
    const [dx, dy] = tangent(c, 0)
    expect(dx).toBeGreaterThan(0)
    expect(dy).toBe(0)
  })
})

describe('dots', () => {
  it('spreads phases through the line', () => {
    const phases = Array.from({ length: 8 }, (_, i) => phaseOf(i, 8))
    expect(new Set(phases.map((p) => Math.floor(p * 8))).size).toBeGreaterThanOrEqual(7)
  })
  it('makes the asked share of dots red', () => {
    const n = 20
    const red = Array.from({ length: n }, (_, i) => isErrorDot(i, 0.25)).filter(Boolean).length
    expect(red).toBe(5)
    expect(isErrorDot(3, 0)).toBe(false)
  })
})
