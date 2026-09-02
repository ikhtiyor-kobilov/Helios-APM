import { describe, expect, it } from 'vitest'

import { HERO_GRAPH, along, nodeById, project } from './topology'

describe('the hero graph', () => {
  it('only draws edges between nodes it has', () => {
    for (const edge of HERO_GRAPH.edges) {
      expect(() => nodeById(HERO_GRAPH, edge.from)).not.toThrow()
      expect(() => nodeById(HERO_GRAPH, edge.to)).not.toThrow()
    }
  })

  it('keeps every node inside the unit square', () => {
    for (const node of HERO_GRAPH.nodes) {
      expect(node.x).toBeGreaterThanOrEqual(0)
      expect(node.x).toBeLessThanOrEqual(1)
      expect(node.y).toBeGreaterThanOrEqual(0)
      expect(node.y).toBeLessThanOrEqual(1)
    }
  })

  it('names the demo topology rather than an invented one', () => {
    const ids = HERO_GRAPH.nodes.map((node) => node.id)
    expect(ids).toContain('edge-gateway')
    expect(ids).toContain('checkout')
    expect(ids).toContain('payment')
    expect(ids).toContain('postgres')
  })

  it('projects into the canvas with the inset kept clear', () => {
    const view = { width: 1000, height: 400, inset: 0.1 }
    const topLeft = project({ x: 0, y: 0 }, view)
    const bottomRight = project({ x: 1, y: 1 }, view)

    expect(topLeft.x).toBeCloseTo(40)
    expect(topLeft.y).toBeCloseTo(40)
    expect(bottomRight.x).toBeCloseTo(960)
    expect(bottomRight.y).toBeCloseTo(360)
  })

  it('walks a span from one end of an edge to the other', () => {
    const from = { x: 10, y: 20 }
    const to = { x: 110, y: 220 }

    expect(along(from, to, 0)).toEqual(from)
    expect(along(from, to, 1)).toEqual(to)
    expect(along(from, to, 0.5)).toEqual({ x: 60, y: 120 })
  })
})
