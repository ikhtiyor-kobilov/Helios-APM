import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest'

import { App } from '../App'

/*
 * The service page reads two endpoints — the rollup and the series — and its
 * job is to keep them honest: a bucket the service handled no calls in has no
 * error rate and no latency, and drawing a zero there would invent a
 * measurement nobody took.
 */

function red(calls: number, errorRate: number, p50: number, p95: number, p99: number, at: string) {
  return {
    timestamp: at,
    calls,
    errors: Math.round(calls * errorRate),
    error_rate: errorRate,
    calls_per_sec: calls / 60,
    latency: { p50_ns: p50, p95_ns: p95, p99_ns: p99 },
  }
}

const detail = {
  name: 'checkout',
  environments: ['production'],
  versions: ['v2.1.0'],
  last_seen: new Date().toISOString(),
  calls: 6000,
  errors: 120,
  error_rate: 0.02,
  calls_per_sec: 6.66,
  latency: { p50_ns: 12_000_000, p95_ns: 90_000_000, p99_ns: 240_000_000 },
  range: { from: '', to: '' },
  operations: [
    {
      name: 'POST /checkout',
      kind: 'server',
      calls: 4000,
      errors: 120,
      error_rate: 0.03,
      calls_per_sec: 4.4,
      latency: { p50_ns: 14_000_000, p95_ns: 96_000_000, p99_ns: 250_000_000 },
    },
  ],
  upstreams: [
    {
      service: 'edge-gateway',
      connection_type: 'http',
      calls: 6000,
      errors: 0,
      error_rate: 0,
      calls_per_sec: 6.66,
      latency: { p50_ns: 13_000_000, p95_ns: 91_000_000, p99_ns: 242_000_000 },
    },
  ],
  downstreams: [
    {
      service: 'payment',
      connection_type: 'http',
      calls: 3000,
      errors: 90,
      error_rate: 0.03,
      calls_per_sec: 3.3,
      latency: { p50_ns: 40_000_000, p95_ns: 180_000_000, p99_ns: 300_000_000 },
    },
  ],
}

const series = {
  service: 'checkout',
  range: { from: '', to: '' },
  step_seconds: 60,
  points: [
    red(300, 0.01, 10_000_000, 80_000_000, 200_000_000, '2026-09-02T09:58:00Z'),
    red(0, 0, 0, 0, 0, '2026-09-02T09:59:00Z'),
    red(420, 0.04, 16_000_000, 120_000_000, 280_000_000, '2026-09-02T10:00:00Z'),
  ],
}

function stubApi(serviceResponse: { status?: number; body: unknown } = { body: detail }) {
  const urls: string[] = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      urls.push(url)

      if (url.startsWith('/api/v1/services/')) {
        return new Response(JSON.stringify(serviceResponse.body), {
          status: serviceResponse.status ?? 200,
          headers: { 'Content-Type': 'application/json' },
        })
      }
      const body = url.startsWith('/api/v1/metrics/red')
        ? series
        : url.startsWith('/api/v1/health')
          ? { status: 'ok', version: 'v2.4.1' }
          : { range: { from: '', to: '' }, services: [] }

      return new Response(JSON.stringify(body), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      })
    }),
  )
  return urls
}

function renderService(path = '/services/checkout?range=15m') {
  return render(
    <MemoryRouter initialEntries={[path]}>
      <App />
    </MemoryRouter>,
  )
}

afterEach(() => {
  vi.unstubAllGlobals()
})

/*
 * Pay for the lazy route before the assertions start.
 *
 * The console's routes are `lazy` imports, so a test that renders <App /> and
 * then waits for the page is also waiting for Vite to transform that module —
 * once per file, in the first test, inside a `waitFor` that is measuring
 * something else. On a loaded box that is seconds, and what fails is whichever
 * assertion happened to be first. It is the test environment's cost and not
 * the console's: a browser fetches a built chunk of a few kilobytes rather
 * than transforming TypeScript.
 */
beforeAll(async () => {
  await import('./ServiceDetail')
})

describe('the service page', () => {
  it('asks for a series at the step the window implies', async () => {
    const urls = stubApi()
    renderService()

    await waitFor(() => expect(urls.some((url) => url.startsWith('/api/v1/metrics/red'))).toBe(true))

    // Two series are read: the charts' at the window's step, and the tiles'
    // coarser one. The charts' is the one this is about.
    await waitFor(() =>
      expect(urls.some((url) => url.startsWith('/api/v1/metrics/red') && url.includes('step=30s'))).toBe(true),
    )
    const red = urls.filter((url) => url.startsWith('/api/v1/metrics/red'))
    expect(red.every((url) => url.includes('service=checkout'))).toBe(true)
  })

  it('leads with the rollup the operator came for', async () => {
    stubApi()
    renderService()

    await waitFor(() => expect(screen.getByText('6.66/s')).toBeInTheDocument())
    // The error chart's axis now steps 0.5/1/1.5/2.0%, so the tile is named.
    expect(screen.getByText('2.0%', { selector: '.stat-value' })).toBeInTheDocument()
    expect(screen.getByText('90 ms')).toBeInTheDocument()
  })

  it('gives each measure its own chart rather than one pair of axes', async () => {
    stubApi()
    renderService()

    await waitFor(() =>
      expect(screen.getByRole('img', { name: 'Calls per second for checkout' })).toBeInTheDocument(),
    )
    expect(screen.getByRole('img', { name: 'Error rate for checkout' })).toBeInTheDocument()
    expect(screen.getByRole('img', { name: 'Latency percentiles for checkout' })).toBeInTheDocument()
  })

  it('reports a bucket with no calls as no data, not as a zero', async () => {
    stubApi()
    renderService()

    const table = await screen.findByRole('table', { name: 'Error rate for checkout' })
    expect(within(table).getAllByText('no data').length).toBeGreaterThan(0)
  })

  it('lists the operations and the services on either side, each on its own tab', async () => {
    stubApi()
    renderService()

    await userEvent.click(await screen.findByRole('tab', { name: /Operations/ }))
    await waitFor(() => expect(screen.getByText('POST /checkout')).toBeInTheDocument())
    await userEvent.click(screen.getByRole('tab', { name: /Callers & dependencies/ }))
    expect(screen.getByRole('link', { name: 'edge-gateway' })).toHaveAttribute(
      'href',
      expect.stringContaining('/services/edge-gateway'),
    )
    expect(screen.getByRole('link', { name: 'payment' })).toBeInTheDocument()
  })

  it('keeps the window when it links on to the map or the trace list', async () => {
    stubApi()
    renderService()

    await waitFor(() => expect(screen.getByRole('link', { name: 'Its traces' })).toBeInTheDocument())
    expect(screen.getByRole('link', { name: 'Its traces' })).toHaveAttribute(
      'href',
      expect.stringContaining('range=15m'),
    )
  })

  it('explains an idle service instead of showing a 404', async () => {
    stubApi({ status: 404, body: { error: { code: 'not_found', message: 'service not found' } } })
    renderService()

    await waitFor(() =>
      expect(screen.getByText('No spans from checkout in this window')).toBeInTheDocument(),
    )
  })
})
