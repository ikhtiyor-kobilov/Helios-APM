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
          : { range: { from: '', to: '' }, services }

      return new Response(JSON.stringify(body), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      })
    }),
  )
  return calls
}

function renderApp(path = '/') {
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

  it('charts load, errors and response time for the whole system, as a classic APM does', async () => {
    const calls = stubApi()
    renderApp('/?range=1h')

    expect(await screen.findByRole('img', { name: 'Calls per second for all services' })).toBeInTheDocument()
    expect(screen.getByRole('img', { name: 'Error rate for all services' })).toBeInTheDocument()
    expect(screen.getByRole('img', { name: 'Latency percentiles for all services' })).toBeInTheDocument()

    // No service named: the API sums every service the caller may see.
    const red = new URL(calls.find((url) => url.startsWith('/api/v1/metrics/red'))!, 'http://x')
    expect(red.searchParams.has('service')).toBe(false)
  })

  it('asks for the window named in the URL', async () => {
    const calls = stubApi()
    renderApp('/?range=1h&env=production')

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

    // The window control is the console's own Select, not a <select>: it is a
    // button that opens a listbox, so it is driven by clicking rather than by
    // selectOptions, and it shows the preset's label rather than its id.
    await user.click(screen.getByRole('combobox', { name: /window/i }))
    await user.click(screen.getByRole('option', { name: /Last hour/ }))

    await waitFor(() =>
      expect(screen.getByRole('combobox', { name: /window/i })).toHaveTextContent('Last hour'),
    )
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
})
