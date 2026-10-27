import { render, screen, within } from '@testing-library/react'
import { MemoryRouter } from 'react-router'
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest'

import { App } from '../App'

/*
 * "Why was this one slow?" end to end: the page finds the typical run of the
 * same request by itself, and says in one sentence which call made the
 * difference.
 */

const SLOW = '4bf92f3577b34da6a3ce929d0e0e4736'
const TYPICAL = '0af7651916cd43dd8448eb211c80319c'

function at(ms: number): string {
  return new Date(Date.UTC(2026, 8, 2, 10, 0, 0) + ms).toISOString()
}

function trace(id: string, chargeMs: number) {
  return {
    trace_id: id,
    start: at(0),
    end: at(20 + chargeMs),
    duration_ns: (20 + chargeMs) * 1e6,
    root_service: 'edge-gateway',
    root_operation: 'POST /checkout',
    span_count: 2,
    error_count: 0,
    services: ['edge-gateway', 'payment'],
    environment: 'production',
    spans: [
      {
        span_id: '0000000000000001',
        parent_span_id: '',
        service: 'edge-gateway',
        service_version: '',
        operation: 'POST /checkout',
        kind: 'server',
        start: at(0),
        duration_ns: (20 + chargeMs) * 1e6,
        status: 'ok',
      },
      {
        span_id: '0000000000000002',
        parent_span_id: '0000000000000001',
        service: 'payment',
        service_version: '',
        operation: 'POST /charge',
        kind: 'client',
        start: at(10),
        duration_ns: chargeMs * 1e6,
        status: 'ok',
      },
    ],
  }
}

function stubApi({ candidates }: { candidates: unknown[] }) {
  const calls: string[] = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      calls.push(url)
      const json = (body: unknown) =>
        new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
      if (url.startsWith(`/api/v1/traces/${SLOW}`)) return json(trace(SLOW, 900))
      if (url.startsWith(`/api/v1/traces/${TYPICAL}`)) return json(trace(TYPICAL, 100))
      if (url.startsWith('/api/v1/traces')) return json({ range: { from: '', to: '' }, traces: candidates })
      if (url.startsWith('/api/v1/health')) return json({ status: 'ok', version: 'v2.4.1' })
      return json({ range: { from: '', to: '' }, services: [] })
    }),
  )
  return calls
}

function renderCompare(search: string) {
  return render(
    <MemoryRouter initialEntries={[`/traces/compare?${search}`]}>
      <App />
    </MemoryRouter>,
  )
}

const summary = (id: string, ms: number) => ({
  trace_id: id,
  start: at(0),
  end: at(ms),
  duration_ns: ms * 1e6,
  root_service: 'edge-gateway',
  root_operation: 'POST /checkout',
  span_count: 2,
  error_count: 0,
  services: null,
  environment: 'production',
})

afterEach(() => {
  vi.unstubAllGlobals()
})

beforeAll(async () => {
  await import('./TraceCompare')
})

describe('comparing a slow trace with a typical one', () => {
  it('finds the typical run itself and names the call that made the difference', async () => {
    const calls = stubApi({ candidates: [summary(SLOW, 920), summary(TYPICAL, 120)] })
    renderCompare(`a=${SLOW}`)

    expect(await screen.findByText(/payment › POST \/charge took 800 ms longer on the critical path/)).toBeInTheDocument()
    // The baseline was searched for among the same request's successful runs.
    const search = calls.find((url) => url.startsWith('/api/v1/traces?'))!
    expect(search).toContain('operation=POST+%2Fcheckout')
    expect(search).toContain('status=ok')

    const table = screen.getByRole('table')
    const charge = within(table).getByRole('link', { name: 'payment › POST /charge' })
    expect(charge).toHaveAttribute('href', `/traces/${SLOW}?span=0000000000000002`)
  })

  it('asks for a trace to compare with when there is no typical run', async () => {
    stubApi({ candidates: [summary(SLOW, 920)] })
    renderCompare(`a=${SLOW}`)

    expect(await screen.findByText('No typical run to compare with')).toBeInTheDocument()
    expect(screen.getByLabelText('Compare with trace')).toBeInTheDocument()
  })
})
