import { describe, expect, it } from 'vitest'

import { SpanFlow, mulberry32 } from './spans'
import type { HeroEdge } from './topology'

const clean: HeroEdge[] = [{ from: 'a', to: 'b', weight: 1, errorRate: 0 }]
const failing: HeroEdge[] = [{ from: 'a', to: 'b', weight: 1, errorRate: 1 }]

function run(flow: SpanFlow, seconds: number, dt = 1 / 60) {
  for (let elapsed = 0; elapsed < seconds; elapsed += dt) flow.step(dt)
}

describe('the span field', () => {
  it('draws the same picture on every machine', () => {
    const first = new SpanFlow(clean)
    const second = new SpanFlow(clean)
    run(first, 3)
    run(second, 3)

    expect(second.spans.map((span) => span.t)).toEqual(first.spans.map((span) => span.t))
    expect(second.spans.length).toBeGreaterThan(0)
  })

  it('emits at the rate the edge weight asks for', () => {
    const flow = new SpanFlow([{ from: 'a', to: 'b', weight: 1, errorRate: 0 }], { rate: 10 })
    run(flow, 1)

    // Ten a second, minus however many crossed and were retired inside it.
    expect(flow.spans.length).toBeGreaterThan(4)
    expect(flow.spans.length).toBeLessThanOrEqual(10)
  })

  it('carries each span from the caller to the callee', () => {
    const flow = new SpanFlow(clean, { rate: 1 })
    // One a second, so the first frame emits nothing: the credit has to add up.
    run(flow, 1.1)
    const span = flow.spans[0]!
    expect(span.t).toBeGreaterThan(0)

    const before = span.t
    run(flow, 0.5)
    expect(span.t).toBeGreaterThan(before)
    expect(span.t).toBeLessThanOrEqual(1)
  })

  it('retires a successful call the moment it arrives', () => {
    const flow = new SpanFlow(clean, { rate: 2 })
    run(flow, 12)

    expect(flow.spans.every((span) => span.t < 1)).toBe(true)
  })

  it('holds a failed call at the end and fades it out', () => {
    const flow = new SpanFlow(failing, { rate: 2, decaySeconds: 1 })
    run(flow, 6)

    const arrived = flow.spans.filter((span) => span.t === 1)
    expect(arrived.length).toBeGreaterThan(0)
    expect(arrived.every((span) => span.error)).toBe(true)
    expect(arrived.every((span) => span.fade > 0 && span.fade <= 1)).toBe(true)

    // Nothing is kept forever: stop emitting, and the field empties.
    const held = flow.spans.length
    run(flow, 8)
    expect(flow.spans.length).toBeLessThanOrEqual(held)
    expect(flow.spans.some((span) => span.fade <= 0)).toBe(false)
  })

  it('fails roughly the share of calls the edge says it fails', () => {
    const flow = new SpanFlow([{ from: 'a', to: 'b', weight: 1, errorRate: 0.25 }], { rate: 60 })
    run(flow, 4)

    const errors = flow.spans.filter((span) => span.error).length
    const share = errors / flow.spans.length
    expect(share).toBeGreaterThan(0.1)
    expect(share).toBeLessThan(0.45)
  })

  it('never grows past its cap, however long it runs', () => {
    const flow = new SpanFlow(clean, { rate: 500, maxSpans: 50 })
    run(flow, 20)

    expect(flow.spans.length).toBeLessThanOrEqual(50)
  })

  it('survives the seconds a backgrounded tab hands back', () => {
    const flow = new SpanFlow(clean, { rate: 10 })
    run(flow, 2)
    const before = flow.spans.length

    flow.step(45)

    expect(flow.spans.length).toBeLessThanOrEqual(before + 10)
    expect(flow.spans.every((span) => Number.isFinite(span.t) && span.t <= 1)).toBe(true)
  })

  it('ignores a frame with no time in it', () => {
    const flow = new SpanFlow(clean)
    flow.step(0)
    flow.step(Number.NaN)
    flow.step(-1)

    expect(flow.spans).toHaveLength(0)
  })
})

describe('mulberry32', () => {
  it('repeats its stream for a seed and stays inside the unit interval', () => {
    const first = mulberry32(7)
    const second = mulberry32(7)

    for (let i = 0; i < 200; i++) {
      const value = first()
      expect(value).toBe(second())
      expect(value).toBeGreaterThanOrEqual(0)
      expect(value).toBeLessThan(1)
    }
  })
})
