import { describe, expect, it } from 'vitest'

import type { Topology } from '../lib/api'
import { HEALTH_RGB } from '../lib/health'
import {
  MAX_NODE_RADIUS,
  MIN_NODE_RADIUS,
  buildModel,
  edgeEndpoints,
  edgeWidthFor,
  hitCard,
  radiusFor,
} from './scene'

function red(calls: number, errors = 0) {
  return {
    calls,
    errors,
    error_rate: calls === 0 ? 0 : errors / calls,
    calls_per_sec: calls / 900,
    latency: { p50_ns: 1e6, p95_ns: 5e6, p99_ns: 9e6 },
  }
}

const topology: Topology = {
  range: { from: '2026-08-31T11:45:00Z', to: '2026-08-31T12:00:00Z' },
  nodes: [
    { name: 'edge-gateway', kind: 'service', environments: ['production'], versions: null, last_seen: '', ...red(9000) },
    { name: 'checkout', kind: 'service', environments: ['production'], versions: null, last_seen: '', ...red(4000, 800) },
    { name: 'postgres', kind: 'infrastructure', environments: null, versions: null, last_seen: '', ...red(4000) },
  ],
  edges: [
    { client: 'edge-gateway', server: 'checkout', connection_type: 'http', timeout_rate: 0, ...red(4000, 800) },
    { client: 'checkout', server: 'postgres', connection_type: 'db', timeout_rate: 0, ...red(4000) },
  ],
}

describe('buildModel', () => {
  it('gives every node a health colour and a placed position', () => {
    const model = buildModel(topology)

    expect(model.order).toEqual(['edge-gateway', 'checkout', 'postgres'])
    expect(model.nodes.get('checkout')!.health).toBe('critical')
    expect(model.nodes.get('checkout')!.color).toEqual(HEALTH_RGB.critical)
    expect(model.layout.get('postgres')).toBeDefined()
  })

  it('records neighbours in both directions, for focus dimming', () => {
    const model = buildModel(topology)

    expect([...model.neighbours.get('checkout')!].sort()).toEqual(['edge-gateway', 'postgres'])
    expect([...model.neighbours.get('postgres')!]).toEqual(['checkout'])
  })

  it('sizes infrastructure below a service carrying the same traffic', () => {
    const model = buildModel(topology)

    expect(model.nodes.get('postgres')!.radius).toBeLessThan(model.nodes.get('checkout')!.radius)
  })
})

describe('radiusFor', () => {
  it('stays inside the size range at both extremes', () => {
    expect(radiusFor(0, 1000, 'service')).toBeCloseTo(MIN_NODE_RADIUS)
    expect(radiusFor(1000, 1000, 'service')).toBeCloseTo(MAX_NODE_RADIUS)
  })

  it('compresses the range so a quiet service is still hittable', () => {
    // A service with a hundredth of the traffic keeps well over a tenth of the
    // radius; a linear scale would make it a dot.
    const busy = radiusFor(1000, 1000, 'service')
    const quiet = radiusFor(10, 1000, 'service')
    expect(quiet).toBeGreaterThan(busy * 0.35)
  })

  it('survives an empty window without dividing by zero', () => {
    expect(Number.isFinite(radiusFor(0, 0, 'service'))).toBe(true)
  })
})

describe('edgeWidthFor', () => {
  it('never falls below a visible hairline', () => {
    expect(edgeWidthFor(0, 5000)).toBeGreaterThanOrEqual(1)
    expect(edgeWidthFor(5000, 5000)).toBeGreaterThan(edgeWidthFor(50, 5000))
  })
})

describe('hitCard', () => {
  it('tests the card, not the circle the layout keeps apart', () => {
    const model = buildModel(topology)
    const placed = model.layout.get('checkout')!
    const view = model.nodes.get('checkout')!

    // Inside the card.
    expect(hitCard(model, placed.x, placed.y)).toBe('checkout')
    expect(hitCard(model, placed.x + view.width / 2 - 2, placed.y)).toBe('checkout')

    // Beyond its edge but well inside its bounding circle — which is where the
    // map used to select a node from a finger's width of empty space.
    expect(hitCard(model, placed.x + view.width / 2 + 20, placed.y + view.height / 2 + 20)).toBeNull()
  })
})

describe('edgeEndpoints', () => {
  it('stops each end at its own card rather than at its centre', () => {
    const from = { x: 0, y: 0, width: 100, height: 40 }
    const to = { x: 400, y: 0, width: 100, height: 40 }
    const { ax, ay, bx, by } = edgeEndpoints(from, to, 0)

    // Straight across, so both ends leave through a vertical wall.
    expect(ax).toBeCloseTo(50)
    expect(bx).toBeCloseTo(350)
    expect(ay).toBeCloseTo(0)
    expect(by).toBeCloseTo(0)
  })

  it('leaves through whichever wall the ray actually reaches first', () => {
    // Straight down: the horizontal walls are nearer than the vertical ones.
    const { by } = edgeEndpoints(
      { x: 0, y: 0, width: 200, height: 40 },
      { x: 0, y: 400, width: 200, height: 40 },
      0,
    )
    expect(by).toBeCloseTo(380)
  })

  it('has no direction to leave along when two nodes coincide', () => {
    // Honest rather than NaN: there is no edge to draw yet, and the layout
    // separates them within a frame.
    const box = { x: 12, y: 12, width: 100, height: 40 }
    expect(edgeEndpoints(box, box)).toEqual({ ax: 12, ay: 12, bx: 12, by: 12 })
  })
})
