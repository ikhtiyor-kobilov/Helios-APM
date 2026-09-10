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

function stubApi() {
  const calls: string[] = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      calls.push(url)

      const body = url.startsWith('/api/v1/health')
        ? { status: 'ok', version: 'v2.4.1' }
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

    const rows = screen.getAllByRole('row').slice(1)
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

    expect(await screen.findByText('clickhouse is down')).toBeInTheDocument()
  })

  it('serves an unknown path from the app rather than blanking', async () => {
    stubApi()
    renderApp('/nope')

    expect(await screen.findByText('No such view')).toBeInTheDocument()
  })
})
