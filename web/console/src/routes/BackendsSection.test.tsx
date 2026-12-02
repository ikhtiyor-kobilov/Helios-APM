import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter } from 'react-router'

import { BackendsSection as Backends } from './BackendsSection'
import { I18nProvider } from '../i18n/I18nProvider'
import { QueryProvider } from '../state/query'

/*
 * The page that puts a number on "the database is slow".
 */

interface Call {
  url: string
}

let calls: Call[] = []

function stub(bodies: { match: string; body: unknown }[]) {
  calls = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      calls.push({ url })
      // Longest match first: /backends/orders-db also contains /backends.
      const hit = [...bodies].sort((a, b) => b.match.length - a.match.length).find((b) => url.includes(b.match))
      return {
        ok: true,
        status: 200,
        statusText: '200',
        json: async () => hit?.body ?? {},
      }
    }) as unknown as typeof fetch,
  )
}

function show() {
  return render(
    <MemoryRouter initialEntries={['/databases?range=1h']}>
      <I18nProvider initial="en">
        <QueryProvider>
          <Backends />
        </QueryProvider>
      </I18nProvider>
    </MemoryRouter>,
  )
}

const backend = {
  name: 'orders-db',
  technology: 'postgresql',
  connection_type: 'db',
  calls: 40_000,
  errors: 12,
  error_rate: 0.0003,
  calls_per_sec: 11,
  latency: { p50_ns: 2e6, p95_ns: 40e6, p99_ns: 120e6 },
  callers: ['checkout', 'orders'],
  total_ns: 900e9,
}

beforeEach(() => {
  calls = []
})

afterEach(() => vi.unstubAllGlobals())

describe('the backends page', () => {
  it('shows what is called, what it is, and how long the estate waits on it', async () => {
    stub([{ match: '/backends', body: { backends: [backend] } }])
    show()

    await waitFor(() => expect(screen.getByText('orders-db')).toBeInTheDocument())
    // What the callers said it was. A row reading `postgresql` instead of a
    // name is a peer.service nobody set.
    expect(screen.getByText('postgresql')).toBeInTheDocument()
    expect(screen.getByText('2 callers')).toBeInTheDocument()
  })

  it('opens one backend and lists what is actually asked of it', async () => {
    stub([
      { match: '/backends?', body: { backends: [backend] } },
      {
        match: '/edges/red',
        body: { service: '', operation: '-> orders-db', range: { from: '2026-09-16T03:00:00Z', to: '2026-09-16T04:00:00Z' }, step_seconds: 60, points: [] },
      },
      {
        match: '/backends/orders-db',
        body: {
          ...backend,
          range: { from: '2026-09-16T03:00:00Z', to: '2026-09-16T04:00:00Z' },
          caller_detail: [
            {
              service: 'checkout',
              calls: 30_000,
              errors: 0,
              error_rate: 0,
              calls_per_sec: 8,
              latency: { p50_ns: 2e6, p95_ns: 30e6, p99_ns: 90e6 },
              total_ns: 700e9,
            },
          ],
          statements_from: '2026-09-09T00:00:00Z',
          statements: [
            {
              statement: 'SELECT * FROM orders WHERE id = ?',
              calls: 20_000,
              errors: 3,
              total_ns: 400e9,
              avg_ns: 20e6,
              p95_ns: 60e6,
              max_ns: 900e6,
            },
          ],
        },
      },
    ])

    const user = userEvent.setup()
    show()

    await user.click(await screen.findByRole('button', { name: /orders-db/ }))

    // The statement with its literals collapsed: a thousand queries that
    // differ only in an order id are one statement taken a thousand times.
    expect(await screen.findByTitle('SELECT * FROM orders WHERE id = ?')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'checkout' })).toHaveAttribute(
      'href',
      '/services/checkout',
    )
    // And the page says where the statements start, because a month-long
    // window over a week of spans is honest only if it says so.
    expect(screen.getByText(/From the spans still kept/)).toBeInTheDocument()
    // Its own series: every caller's calls into it, with no client named.
    const series = calls.find((c) => c.url.includes('/edges/red'))
    expect(series?.url).toContain('server=orders-db')
    expect(series?.url).not.toContain('client=')
  })

  it('explains an empty estate rather than showing an empty table', async () => {
    stub([{ match: '/backends', body: { backends: [] } }])
    show()

    await waitFor(() =>
      expect(
        screen.getByText('Nothing outside the estate was called in this window'),
      ).toBeInTheDocument(),
    )
    // And says what to do about it, which is the thing that makes a database
    // appear under its own name rather than under its engine's.
    expect(screen.getByText(/peer.service/)).toBeInTheDocument()
  })
})
