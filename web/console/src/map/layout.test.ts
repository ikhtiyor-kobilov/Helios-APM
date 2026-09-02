import { describe, expect, it } from 'vitest'

import { ForceLayout, SETTLED_ENERGY, hash01 } from './layout'

const nodes = ['edge-gateway', 'checkout', 'payment', 'inventory', 'auth', 'postgres'].map((id) => ({
  id,
  radius: 20,
}))

const edges = [
  { source: 'edge-gateway', target: 'checkout' },
  { source: 'checkout', target: 'payment' },
  { source: 'checkout', target: 'inventory' },
  { source: 'edge-gateway', target: 'auth' },
  { source: 'inventory', target: 'postgres' },
]

function distance(layout: ForceLayout, a: string, b: string): number {
  const first = layout.get(a)!
  const second = layout.get(b)!
  return Math.hypot(first.x - second.x, first.y - second.y)
}

describe('ForceLayout', () => {
  it('places the same graph in the same place every time', () => {
    const first = new ForceLayout(nodes, edges)
    const second = new ForceLayout(nodes, edges)

    for (const node of nodes) {
      expect(second.get(node.id)!.x).toBeCloseTo(first.get(node.id)!.x, 9)
      expect(second.get(node.id)!.y).toBeCloseTo(first.get(node.id)!.y, 9)
    }
  })

  it('settles rather than oscillating forever', () => {
    const layout = new ForceLayout(nodes, edges)
    for (let i = 0; i < 600; i++) layout.step()

    expect(layout.energy()).toBeLessThan(SETTLED_ENERGY)
    expect(layout.settled).toBe(true)
  })

  it('pulls connected services closer than unconnected ones', () => {
    const layout = new ForceLayout(nodes, edges)
    for (let i = 0; i < 600; i++) layout.step()

    // checkout calls payment; postgres is two hops away behind inventory.
    expect(distance(layout, 'checkout', 'payment')).toBeLessThan(
      distance(layout, 'checkout', 'postgres'),
    )
  })

  it('keeps every coordinate finite', () => {
    const layout = new ForceLayout(nodes, edges)
    for (let i = 0; i < 400; i++) layout.step()

    for (const node of layout.nodes) {
      expect(Number.isFinite(node.x)).toBe(true)
      expect(Number.isFinite(node.y)).toBe(true)
    }
  })

  it('survives nodes that start on top of each other', () => {
    const layout = new ForceLayout(
      [
        { id: 'a', radius: 20 },
        { id: 'b', radius: 20 },
      ],
      [],
    )
    for (const node of layout.nodes) {
      node.x = 0
      node.y = 0
      node.vx = 0
      node.vy = 0
    }

    layout.step()

    expect(Number.isFinite(layout.get('a')!.x)).toBe(true)
    expect(Number.isFinite(layout.get('b')!.x)).toBe(true)
  })

  it('ignores an edge naming a node the topology did not list', () => {
    const layout = new ForceLayout(
      [{ id: 'a', radius: 20 }],
      [{ source: 'a', target: 'ghost' }],
    )

    expect(layout.nodes).toHaveLength(1)
    expect(layout.get('ghost')).toBeUndefined()
  })

  it('finds the node under a point and nothing under empty space', () => {
    const layout = new ForceLayout([{ id: 'solo', radius: 24 }], [])
    const node = layout.get('solo')!

    expect(layout.hit(node.x, node.y)?.id).toBe('solo')
    expect(layout.hit(node.x + 500, node.y + 500)).toBeNull()
  })

  it('bounds every node it placed', () => {
    const layout = new ForceLayout(nodes, edges)
    const bounds = layout.bounds(0)

    for (const node of layout.nodes) {
      expect(node.x).toBeGreaterThanOrEqual(bounds.minX)
      expect(node.x).toBeLessThanOrEqual(bounds.maxX)
      expect(node.y).toBeGreaterThanOrEqual(bounds.minY)
      expect(node.y).toBeLessThanOrEqual(bounds.maxY)
    }
  })

  it('holds a fixed node still while the rest move', () => {
    const layout = new ForceLayout(nodes, edges)
    const pinned = layout.get('checkout')!
    pinned.fixed = true
    const x = pinned.x
    const y = pinned.y

    for (let i = 0; i < 50; i++) layout.step()

    expect(pinned.x).toBe(x)
    expect(pinned.y).toBe(y)
  })
})

describe('hash01', () => {
  it('is stable and stays inside the unit interval', () => {
    for (const text of ['auth', 'checkout', '', 'a very long service name indeed']) {
      const value = hash01(text)
      expect(value).toBe(hash01(text))
      expect(value).toBeGreaterThanOrEqual(0)
      expect(value).toBeLessThanOrEqual(1)
    }
  })
})
