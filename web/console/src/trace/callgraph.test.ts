import { describe, expect, it } from 'vitest'

import type { CallGraphNode } from '../lib/api'
import { hotPathKeys, visibleCallRows } from './callgraph'

const node = (name: string, extra: Partial<CallGraphNode> = {}): CallGraphNode => ({
  name,
  service: 'orders',
  kind: 'internal',
  start_ns: 0,
  total_ns: 1,
  self_ns: 1,
  share: 0,
  count: 1,
  ...extra,
})

const roots = [
  node('GET /orders', {
    hot_path: true,
    children: [
      node('render', { children: [node('template')] }),
      node('OrderService#load', { hot_path: true, children: [node('SELECT orders', { hot_path: true })] }),
    ],
  }),
]

describe('the call tree as rows', () => {
  it('opens along the hot path and keeps the other branches closed', () => {
    const rows = visibleCallRows(roots, hotPathKeys(roots))
    expect(rows.map((r) => r.node.name)).toEqual(['GET /orders', 'render', 'OrderService#load', 'SELECT orders'])
    expect(rows.map((r) => r.depth)).toEqual([0, 1, 1, 2])
    expect(rows[1]).toMatchObject({ hasChildren: true, open: false })
  })

  it('opens a branch by its path', () => {
    const rows = visibleCallRows(roots, new Set(['0', '0.0']))
    expect(rows.map((r) => r.node.name)).toEqual(['GET /orders', 'render', 'template', 'OrderService#load'])
  })
})
