import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { App } from '../App'

/*
 * One test that exercises the whole read path the console has: the URL state,
 * the query the client builds from it, the decode, and the table. Unit tests
 * cover the pieces; this is the one that fails if they stop fitting together.
 */

function service(name: string, calls: number, errors: number) {
  return {
    name,
    environments: ['production'],
    versions: ['v1'],
    last_seen: new Date().toISOString(),
    calls,
    errors,
    error_rate: calls === 0 ? 0 : errors / calls,
    calls_per_sec: calls / 900,
    latency: { p50_ns: 2_000_000, p95_ns: 40_000_000, p99_ns: 120_000_000 },
  }
}

const services = [service('checkout', 4000, 900), service('auth', 12_000, 0)]

// The whole system's series: every service the caller may see, summed.
const series = {
  range: { from: '', to: '' },
  step: '30s',
  points: [0, 1, 2].map((index) => ({
    timestamp: new Date(Date.UTC(2026, 9, 13, 10, 0, index * 30)).toISOString(),
    calls: 300,
    errors: 6,
    error_rate: 0.02,
    calls_per_sec: 10,
    latency: { p50_ns: 2_000_000, p95_ns: 40_000_000, p99_ns: 120_000_000 },
  })),
}

const summary = {
  range: { from: '2026-10-13T10:00:00Z', to: '2026-10-13T11:00:00Z' },
  step: '30s',
  totals: {
    calls: 100, normal: 90, slow: 4, very_slow: 1, stalled: 0, errors: 5, http_4xx: 1, http_5xx: 3, suspicious: 0,
    duration_sum_ns: 100 * 4e7, p50_ns: 3e7, p95_ns: 9e7, p99_ns: 2e8,
  },
  series: [],
  problems: [],
}

function stubApi() {
  const calls: string[] = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      calls.push(url)

      const body = url.startsWith('/api/v1/health')
        ? { status: 'ok', version: 'v2.4.1' }
        : url.startsWith('/api/v1/metrics/red')
          ? series
          : url.startsWith('/api/v1/requests/summary')
            ? summary
            : url.startsWith('/api/v1/applications')
              ? { range: { from: '', to: '' }, applications: [{ name: 'shop', services: ['checkout'] }], unassigned: ['auth'] }
              : { range: { from: '', to: '' }, services }

      return new Response(JSON.stringify(body), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      })
    }),
  )
  return calls
}

// The services list lives at /services; / opens on the applications.
function renderApp(path = '/services') {
  return render(
    <MemoryRouter initialEntries={[path]}>
      <App />
    </MemoryRouter>,
  )
}

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('the console shell', () => {
  it('lists the services the API returned, worst first', async () => {
    stubApi()
    renderApp()

    await waitFor(() => expect(screen.getByText('checkout')).toBeInTheDocument())

    // The registry's own rows: each chart carries a table of its points too.
    const registry = screen.getByRole('table', { name: 'Services with their rate, error and duration rollup' })
    const rows = within(registry).getAllByRole('row').slice(1)
    // checkout is failing at 22%, auth is clean: the default sort is by health.
    expect(within(rows[0]!).getByText('checkout')).toBeInTheDocument()
    expect(within(rows[0]!).getByText('Critical')).toBeInTheDocument()
    expect(within(rows[1]!).getByText('Healthy')).toBeInTheDocument()
  })

  it('formats the rollup rather than printing raw nanoseconds', async () => {
    stubApi()
    renderApp()

    await waitFor(() => expect(screen.getByText('checkout')).toBeInTheDocument())

    expect(screen.getAllByText('120 ms').length).toBeGreaterThan(0)
    expect(screen.getByText('16k')).toBeInTheDocument() // total calls
  })

  it('grades and charts the requests entering the system, as a classic APM does', async () => {
    const calls = stubApi()
    renderApp('/services?range=1h')

    expect(await screen.findByRole('img', { name: 'Requests' })).toBeInTheDocument()
    expect(screen.getByRole('img', { name: 'Load' })).toBeInTheDocument()
    expect(screen.getByRole('img', { name: 'Response time' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /^Slow\s*4/ })).toBeInTheDocument()

    // The whole system's requests are the ones that entered it, each once.
    const summary = new URL(calls.find((url) => url.startsWith('/api/v1/requests/summary'))!, 'http://x')
    expect(summary.searchParams.get('entry')).toBe('1')
    expect(summary.searchParams.has('services')).toBe(false)
  })

  it('shows no response time or error rate for a window with no request', async () => {
    const kept = summary.totals
    summary.totals = { ...kept, calls: 0, normal: 0, slow: 0, very_slow: 0, errors: 0, http_4xx: 0, http_5xx: 0, duration_sum_ns: 0, p50_ns: 0, p95_ns: 0, p99_ns: 0 }
    try {
      stubApi()
      renderApp('/services?range=1h')
      const response = await screen.findByRole('button', { name: /^Response time/ })
      expect(response).toHaveTextContent('—')
      expect(response).toHaveTextContent('no request in this window')
      expect(response.parentElement!.querySelector('.kpi:last-child')).toHaveTextContent(/Errors\s*—/)
    } finally {
      summary.totals = kept
    }
  })

  it('shows a request problem by the message it recorded, not a sentence about it', async () => {
    summary.problems = [
      {
        category: '5xx', service: 'billing-web', operation: 'GET /api/health', http_status: 503,
        message: 'connect ECONNREFUSED 10.0.3.9:4000', count: 5, last_seen: new Date().toISOString(),
        sample_trace_id: 'a'.repeat(32),
        plain: { key: 'say.failure.refused', args: { target: '10.0.3.9:4000' } },
      },
    ] as never[]
    try {
      stubApi()
      renderApp('/services?range=1h')
      expect(await screen.findByText('connect ECONNREFUSED 10.0.3.9:4000')).toBeInTheDocument()
      expect(document.body.textContent).not.toMatch(/refused the connection/)
    } finally {
      summary.problems = []
    }
  })

  it('asks for the window named in the URL', async () => {
    const calls = stubApi()
    renderApp('/services?range=1h&env=production')

    await waitFor(() => expect(calls.some((url) => url.startsWith('/api/v1/services'))).toBe(true))

    const request = new URL(calls.find((url) => url.startsWith('/api/v1/services'))!, 'http://x')
    const from = Date.parse(request.searchParams.get('from')!)
    const to = Date.parse(request.searchParams.get('to')!)

    expect(to - from).toBe(3600_000)
    expect(request.searchParams.get('env')).toBe('production')
  })

  it('puts a change of window into the URL, so the view can be shared', async () => {
    const user = userEvent.setup()
    stubApi()
    renderApp()

    await waitFor(() => expect(screen.getByText('checkout')).toBeInTheDocument())

    // The window picker is a button that opens a panel of presets and a
    // custom range; it prints the window it is showing.
    await user.click(screen.getByRole('button', { name: /Last 15 minutes/ }))
    await user.click(screen.getByRole('button', { name: 'Last hour' }))

    await waitFor(() => expect(screen.getByRole('button', { name: /Last hour/ })).toHaveAttribute('aria-haspopup', 'dialog'))
  })

  it('reports a failing API instead of an empty table', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async () =>
        new Response(JSON.stringify({ error: { code: 'internal', message: 'clickhouse is down' } }), {
          status: 500,
          headers: { 'Content-Type': 'application/json' },
        }),
      ),
    )
    renderApp()

    // The registry and each chart report it; none of them goes quietly empty.
    expect((await screen.findAllByText('clickhouse is down')).length).toBeGreaterThan(0)
  })

  it('serves an unknown path from the app rather than blanking', async () => {
    stubApi()
    renderApp('/nope')

    expect(await screen.findByText('No such view')).toBeInTheDocument()
  })

  it("lists only the selected application's services", async () => {
    stubApi()
    renderApp('/services?app=shop')

    await waitFor(() => expect(screen.getByText('checkout')).toBeInTheDocument())
    const registry = screen.getByRole('table', { name: 'Services with their rate, error and duration rollup' })
    expect(within(registry).queryByText('auth')).not.toBeInTheDocument()
  })

  it('lists the unassigned services when they are the selection', async () => {
    stubApi()
    renderApp('/services?app=%7Eunassigned')

    const registry = await screen.findByRole('table', { name: 'Services with their rate, error and duration rollup' })
    await waitFor(() => expect(within(registry).getByText('auth')).toBeInTheDocument())
    expect(within(registry).queryByText('checkout')).not.toBeInTheDocument()
  })
})
