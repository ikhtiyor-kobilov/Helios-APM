import { describe, expect, it } from 'vitest'

import type { BusinessTransaction } from '../lib/api'
import { filterTransactions, methodOf, methodsOf } from './filter'

function tx(over: Partial<BusinessTransaction>): BusinessTransaction {
  return {
    service: 'orders',
    name: 'GET /orders/{id}',
    calls: 100,
    errors: 0,
    error_rate: 0,
    calls_per_sec: 1,
    latency: { p50_ns: 1, p95_ns: 2, p99_ns: 3, max_ns: 4 },
    ...over,
  } as BusinessTransaction
}

const health = { normal: 90, slow: 0, very_slow: 0, stalled: 0, failed: 0, baseline_ns: 1, slow_ns: 3, very_slow_ns: 5, stalled_ns: 10 }

describe('methodOf', () => {
  it('reads the HTTP verb a normalized name starts with', () => {
    expect(methodOf('GET /orders/{id}')).toBe('GET')
    expect(methodOf('delete /x')).toBe('')
    expect(methodOf('OrderService/Place')).toBe('')
    expect(methodOf('GETTER /x')).toBe('')
  })

  it('lists the verbs present, in a fixed order', () => {
    expect(methodsOf([tx({ name: 'POST /a' }), tx({ name: 'GET /b' }), tx({ name: 'rpc.Call' }), tx({ name: 'GET /c' })])).toEqual(['GET', 'POST'])
  })
})

describe('filterTransactions', () => {
  const failing = tx({ name: 'POST /pay', errors: 3, error_rate: 0.03 })
  const slow = tx({ name: 'GET /slow', health: { ...health, slow: 2 } })
  const stalled = tx({ name: 'GET /stuck', health: { ...health, stalled: 1 } })
  const regressed = tx({
    name: 'GET /worse',
    service: 'cart',
    status: { level: 'warning', reasons: [{ code: 'latency_regression', level: 'warning', value: 2, threshold: 1.5 }] },
  })
  const fine = tx({ name: 'GET /fine', service: 'cart' })
  const rows = [failing, slow, stalled, regressed, fine]

  it('keeps everything with no filter', () => {
    expect(filterTransactions(rows, {})).toEqual(rows)
  })

  it('narrows by the problem: failed, slow (any of the three slow grades), regressed', () => {
    expect(filterTransactions(rows, { problem: 'failed' })).toEqual([failing])
    expect(filterTransactions(rows, { problem: 'slow' })).toEqual([slow, stalled])
    expect(filterTransactions(rows, { problem: 'regressed' })).toEqual([regressed])
  })

  it('narrows by entry service, verb and name, all at once', () => {
    expect(filterTransactions(rows, { entry: 'cart' })).toEqual([regressed, fine])
    expect(filterTransactions(rows, { method: 'POST' })).toEqual([failing])
    expect(filterTransactions(rows, { entry: 'cart', query: 'fin' })).toEqual([fine])
  })

  it('matches the query against the entry service too', () => {
    expect(filterTransactions(rows, { query: 'CART' })).toEqual([regressed, fine])
  })

  it('treats an unknown problem as no filter rather than hiding every row', () => {
    expect(filterTransactions(rows, { problem: 'nonsense' })).toEqual(rows)
  })
})
