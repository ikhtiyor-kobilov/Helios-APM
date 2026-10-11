import { describe, expect, it } from 'vitest'

import { byVerdict, levelOf, reasonParams, txHref } from './status'
import type { BusinessTransaction } from '../lib/api'

const tx = (name: string, level: 'critical' | 'warning' | 'normal' | 'unknown' | null, calls = 100): BusinessTransaction => ({
  service: 'checkout',
  name,
  calls,
  errors: 0,
  error_rate: 0,
  calls_per_sec: 1,
  latency: { p50_ns: 1, p95_ns: 1, p99_ns: 1 },
  ...(level ? { status: { level } } : {}),
})

describe('transaction verdicts', () => {
  it('reads a missing verdict as unknown, not normal', () => {
    expect(levelOf(tx('a', null))).toBe('unknown')
  })

  it('orders worst first, then busiest', () => {
    const sorted = [tx('ok', 'normal', 900), tx('bad', 'critical', 5), tx('meh', 'warning'), tx('busy-bad', 'critical', 50)].sort(byVerdict)
    expect(sorted.map((row) => row.name)).toEqual(['busy-bad', 'bad', 'meh', 'ok'])
  })

  it('writes shares as percentages and regressions as multiples', () => {
    expect(reasonParams({ code: 'errors', level: 'critical', value: 0.125, threshold: 0.1 }).value).toBe('13%')
    expect(reasonParams({ code: 'latency_regression', level: 'warning', value: 2.46, threshold: 2 })).toEqual({ value: '2.5×', threshold: '2×' })
  })

  it('links by query, so a name with slashes survives', () => {
    const href = txHref({ service: 'checkout', name: 'GET /orders/{id}' }, '?range=1h')
    const params = new URLSearchParams(href.split('?')[1])
    expect(href.startsWith('/transactions/view?')).toBe(true)
    expect(params.get('name')).toBe('GET /orders/{id}')
    expect(params.get('range')).toBe('1h')
  })
})
