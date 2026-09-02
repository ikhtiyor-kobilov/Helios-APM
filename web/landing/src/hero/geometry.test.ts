import { describe, expect, it } from 'vitest'

import { COLORS, discs, layout } from './geometry'
import { HERO_GRAPH, nodeById, project } from './topology'
import type { Span } from './spans'

const view = { width: 1200, height: 480, inset: 0.06 }

function span(overrides: Partial<Span> = {}): Span {
  return { edge: 0, t: 0.5, speed: 0.3, error: false, fade: 1, ...overrides }
}

describe('the hero layout', () => {
  it('keeps every node on the canvas', () => {
    const placed = layout(HERO_GRAPH, view)

    for (const { point, radius } of placed.nodes) {
      expect(point.x).toBeGreaterThan(radius / 4)
      expect(point.x).toBeLessThan(view.width)
      expect(point.y).toBeGreaterThan(radius / 4)
      expect(point.y).toBeLessThan(view.height)
    }
  })

  it('draws each edge between the two nodes it names', () => {
    const placed = layout(HERO_GRAPH, view)

    HERO_GRAPH.edges.forEach((edge, index) => {
      const from = project(nodeById(HERO_GRAPH, edge.from), view)
      expect(placed.edges[index]!.ax).toBeCloseTo(from.x)
      expect(placed.edges[index]!.ay).toBeCloseTo(from.y)
      expect(placed.ends[index]!.to).toEqual(project(nodeById(HERO_GRAPH, edge.to), view))
    })
  })

  it('makes a busier service bigger and a busier edge wider', () => {
    const placed = layout(HERO_GRAPH, view)
    const gateway = placed.nodes.find((entry) => entry.node.id === 'edge-gateway')!
    const notification = placed.nodes.find((entry) => entry.node.id === 'notification')!

    expect(gateway.radius).toBeGreaterThan(notification.radius)

    const busiest = HERO_GRAPH.edges.indexOf(
      [...HERO_GRAPH.edges].sort((a, b) => b.weight - a.weight)[0]!,
    )
    const quietest = HERO_GRAPH.edges.indexOf(
      [...HERO_GRAPH.edges].sort((a, b) => a.weight - b.weight)[0]!,
    )
    expect(placed.edges[busiest]!.width).toBeGreaterThan(placed.edges[quietest]!.width)
  })
})

describe('the frame', () => {
  it('draws every node and every span', () => {
    const placed = layout(HERO_GRAPH, view)
    const frame = discs(placed, [span(), span({ edge: 1 })], 0)

    expect(frame).toHaveLength(HERO_GRAPH.nodes.length + 2)
    expect(frame.slice(0, HERO_GRAPH.nodes.length).every((disc) => disc.core === 1)).toBe(true)
  })

  it('puts a span where its progress along the edge says', () => {
    const placed = layout(HERO_GRAPH, view)
    const [first] = discs(placed, [span({ t: 0 })], 0).slice(-1)
    const [middle] = discs(placed, [span({ t: 0.5 })], 0).slice(-1)
    const ends = placed.ends[0]!

    expect(first!.x).toBeCloseTo(ends.from.x)
    expect(middle!.x).toBeCloseTo((ends.from.x + ends.to.x) / 2)
    expect(middle!.y).toBeCloseTo((ends.from.y + ends.to.y) / 2)
  })

  it('reddens a failed call and fades it as it decays', () => {
    const placed = layout(HERO_GRAPH, view)
    const [fresh] = discs(placed, [span({ error: true, fade: 1 })], 0).slice(-1)
    const [dying] = discs(placed, [span({ error: true, fade: 0.2 })], 0).slice(-1)

    expect(fresh!.color).toEqual(COLORS.error)
    expect(dying!.alpha).toBeLessThan(fresh!.alpha)
    expect(dying!.radius).toBeGreaterThan(fresh!.radius)
  })

  it('ignores a span whose edge is not on the canvas', () => {
    const placed = layout(HERO_GRAPH, view)
    expect(discs(placed, [span({ edge: 99 })], 0)).toHaveLength(HERO_GRAPH.nodes.length)
  })

  it('breathes: a node is not identical from one moment to the next', () => {
    const placed = layout(HERO_GRAPH, view)
    const still = discs(placed, [], 0)[0]!
    const later = discs(placed, [], 0.4)[0]!

    expect(later.alpha).not.toBeCloseTo(still.alpha, 4)
  })
})
