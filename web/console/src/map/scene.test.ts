import { describe, expect, it } from 'vitest'

import type { Topology } from '../lib/api'
import { HEALTH_RGB } from '../lib/health'
import { MAX_NODE_RADIUS, MIN_NODE_RADIUS, buildModel, edgeWidthFor, radiusFor } from './scene'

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
