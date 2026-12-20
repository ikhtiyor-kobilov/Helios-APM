import { describe, expect, it } from 'vitest'

import type { DashboardPanel } from '../lib/api'
import { movePanel } from './panels'

const a: DashboardPanel = { kind: 'red', signal: 'rate' }
const b: DashboardPanel = { kind: 'red', signal: 'errors' }
const c: DashboardPanel = { kind: 'metric', metric: 'process.cpu.utilization' }

describe('movePanel', () => {
  it('swaps a panel with its neighbour, and goes nowhere past either end', () => {
    expect(movePanel([a, b, c], 1, -1)).toEqual([b, a, c])
    expect(movePanel([a, b, c], 1, 1)).toEqual([a, c, b])
    expect(movePanel([a, b, c], 0, -1)).toEqual([a, b, c])
    expect(movePanel([a, b, c], 2, 1)).toEqual([a, b, c])
  })
})
