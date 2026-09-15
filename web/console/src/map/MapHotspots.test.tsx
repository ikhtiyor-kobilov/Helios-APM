import { render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter } from 'react-router'

import { MapHotspots, rankDependencies, rankOperations, timeSpent } from './MapHotspots'
import { I18nProvider } from '../i18n/I18nProvider'
import { QueryProvider } from '../state/query'
import type { Dependency, OperationSummary } from '../lib/api'

/*
 * Where the requests actually go wrong, split into the two questions that have
 * two different answers: this service's own code, and the things it calls.
 */

function op(name: string, calls: number, errors: number, p50: number): OperationSummary {
  return {
    name,
    kind: 'server',
    calls,
    errors,
    error_rate: calls === 0 ? 0 : errors / calls,
    calls_per_sec: calls / 900,
    latency: { p50_ns: p50, p95_ns: p50 * 3, p99_ns: p50 * 5 },
  }
}

function dep(service: string, connection: string, calls: number, p50: number): Dependency {
  return {
    service,
    connection_type: connection,
    calls,
    errors: 0,
    error_rate: 0,
    calls_per_sec: calls / 900,
    latency: { p50_ns: p50, p95_ns: p50 * 3, p99_ns: p50 * 5 },
  }
}

describe('ranking', () => {
  it('puts the busy middling endpoint above the rare slow one', () => {
    // A four-second endpoint called twice an hour is a curiosity; a 90ms one
    // called forty times a second is where the service's day goes.
    const rows = rankOperations([
      op('GET /report', 2, 0, 4_000e6),
      op('GET /cart', 40_000, 0, 90e6),
    ])
    expect(rows[0]!.name).toBe('GET /cart')
  })

  it('puts anything failing above everything that is merely slow', () => {
    const rows = rankOperations([
      op('GET /cart', 40_000, 0, 90e6),
      op('POST /checkout', 100, 90, 10e6),
    ])
    expect(rows[0]!.name).toBe('POST /checkout')
  })

  it('ranks dependencies the same way', () => {
    const rows = rankDependencies([
      dep('redis', 'db', 90_000, 1e6),
      dep('postgresql', 'db', 9_000, 80e6),
    ])
    expect(rows[0]!.service).toBe('postgresql')
  })

  it('estimates total time from the median, not the tail', () => {
    // The tail would rank a service by how bad its worst minute was rather
    // than by where its time went. It is only ever used to sort.
    expect(timeSpent(op('x', 100, 0, 5e6))).toBe(500e6)
  })
})

function stubFetch(body: Record<string, unknown>) {
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => ({
      ok: true,
      status: 200,
      statusText: '200',
      json: async () => body,
    })) as unknown as typeof fetch,
  )
}

afterEach(() => vi.unstubAllGlobals())

describe('the hotspots panel', () => {
  it('keeps a service’s own endpoints apart from what it calls', async () => {
    stubFetch({
      name: 'checkout',
      operations: [op('POST /checkout', 4000, 40, 20e6)],
      downstreams: [dep('orders', 'db', 9000, 80e6)],
      upstreams: [],
    })

    render(
      <MemoryRouter initialEntries={['/map?range=1h']}>
        <I18nProvider initial="en">
          <QueryProvider>
            <MapHotspots service="checkout" search="?range=1h" refreshMs={0} />
          </QueryProvider>
        </I18nProvider>
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByText('POST /checkout')).toBeInTheDocument())
    // The two headings are the point: one afternoon is spent on code somebody
    // here wrote and the other on a database, and a mixed list hides which.
    expect(screen.getByText(/Where this service’s own time goes/)).toBeInTheDocument()
    expect(screen.getByText('What it is waiting on')).toBeInTheDocument()
    expect(screen.getByText('orders')).toBeInTheDocument()
  })
})
