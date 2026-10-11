import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter, Route, Routes } from 'react-router'

import { Transactions } from './Transactions'
import { TransactionView } from './TransactionView'
import { AuthProvider } from '../auth/AuthProvider'
import { I18nProvider } from '../i18n/I18nProvider'
import { QueryProvider } from '../state/query'

/*
 * Business transactions: the list ranked by verdict, and one transaction taken
 * apart with the reasons it is red written out.
 */

let calls: string[] = []
let posted: { url: string; body: unknown }[] = []

function stub(bodies: { match: string; body: unknown }[]) {
  calls = []
  posted = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      calls.push(url)
      if (url.includes('/auth/me')) {
        return {
          ok: true,
          status: 200,
          statusText: '200',
          json: async () => ({
            user: { id: 1, email: 'sre@example.com', display_name: 'sre', role: 'admin', kind: 'user' },
            permissions: ['telemetry:read', 'slo:read', 'slo:write', 'services:read', 'services:write'],
            scope: { mode: 'all', services: [] },
            auth_enabled: true,
          }),
        }
      }
      if (init?.method === 'POST') posted.push({ url, body: JSON.parse(String(init.body)) })
      const hit = [...bodies].sort((a, b) => b.match.length - a.match.length).find((b) => url.includes(b.match))
      return { ok: true, status: 200, statusText: '200', json: async () => hit?.body ?? {} }
    }) as unknown as typeof fetch,
  )
}

afterEach(() => vi.unstubAllGlobals())

const red = (calls: number, errors: number, p95: number) => ({
  calls,
  errors,
  error_rate: errors / calls,
  calls_per_sec: calls / 3600,
  latency: { p50_ns: p95 / 3, p95_ns: p95, p99_ns: p95 * 2 },
})

const checkout = {
  service: 'gateway',
  name: 'POST /checkout',
  ...red(1000, 150, 900e6),
  services: ['gateway', 'checkout', 'payments'],
  health: { normal: 800, slow: 30, very_slow: 10, stalled: 10, failed: 150, baseline_ns: 120e6, slow_ns: 400e6, very_slow_ns: 750e6, stalled_ns: 1500e6 },
  status: {
    level: 'critical',
    reasons: [{ code: 'errors', level: 'critical', value: 0.15, threshold: 0.1 }],
  },
}

const browse = {
  service: 'gateway',
  name: 'GET /products/{id}',
  ...red(50_000, 2, 40e6),
  status: { level: 'normal' },
}

const health = {
  service: 'gateway',
  name: 'GET /healthz',
  ...red(4, 0, 1e6),
  status: { level: 'unknown', reasons: [{ code: 'low_traffic', level: 'unknown', value: 4, threshold: 10 }] },
}

function showList(path = '/transactions?range=1h') {
  return render(
    <MemoryRouter initialEntries={[path]}>
      <I18nProvider initial="en">
        <AuthProvider>
          <QueryProvider>
            <Routes>
              <Route path="/transactions" element={<Transactions />} />
              <Route path="/transactions/view" element={<p>opened</p>} />
            </Routes>
          </QueryProvider>
        </AuthProvider>
      </I18nProvider>
    </MemoryRouter>,
  )
}

describe('the transactions list', () => {
  it('ranks the critical transaction above the busy healthy one', async () => {
    stub([{ match: '/transactions', body: { transactions: [browse, health, checkout] } }])
    showList()

    await waitFor(() => expect(screen.getByText('POST /checkout')).toBeInTheDocument())
    const rows = screen.getAllByRole('row').slice(1)
    expect(within(rows[0]!).getByText('POST /checkout')).toBeInTheDocument()
    expect(within(rows[1]!).getByText('GET /products/{id}')).toBeInTheDocument()
    // How many need somebody, on the stat rather than left to be counted.
    expect(screen.getByText('1 critical · 0 warning')).toBeInTheDocument()
  })

  it('filters by verdict and by text', async () => {
    stub([{ match: '/transactions', body: { transactions: [browse, health, checkout] } }])
    showList()
    await waitFor(() => expect(screen.getByText('POST /checkout')).toBeInTheDocument())

    await userEvent.click(screen.getByRole('button', { name: /Critical/ }))
    expect(screen.queryByText('GET /products/{id}')).not.toBeInTheDocument()
    expect(screen.getByText('POST /checkout')).toBeInTheDocument()

    await userEvent.click(screen.getByRole('button', { name: /^All/ }))
    await userEvent.type(screen.getByRole('searchbox'), 'products')
    expect(screen.queryByText('POST /checkout')).not.toBeInTheDocument()
    expect(screen.getByText('GET /products/{id}')).toBeInTheDocument()
  })

  it('links each row to its own page, keeping the window', async () => {
    stub([{ match: '/transactions', body: { transactions: [checkout] } }])
    showList()
    await waitFor(() => expect(screen.getByText('POST /checkout')).toBeInTheDocument())

    const link = screen.getByRole('link', { name: /POST \/checkout/ })
    const params = new URLSearchParams(link.getAttribute('href')!.split('?')[1])
    expect(params.get('name')).toBe('POST /checkout')
    expect(params.get('service')).toBe('gateway')
    expect(params.get('range')).toBe('1h')
  })
})

describe('excluded transactions', () => {
  it('lists the rules and adds one for every service', async () => {
    stub([
      { match: '/transactions', body: { transactions: [checkout] } },
      { match: '/transaction-rules', body: { rules: [{ id: 1, service: 'gateway', pattern: 'GET /healthz', note: '', created_at: '' }] } },
    ])
    showList()
    await waitFor(() => expect(screen.getByText('Excluded transactions')).toBeInTheDocument())
    await userEvent.click(screen.getByText('Excluded transactions'))
    expect(screen.getByText('GET /healthz')).toBeInTheDocument()

    await userEvent.type(screen.getByRole('textbox', { name: 'Transaction name or pattern' }), 'GET /internal/*')
    await userEvent.click(screen.getByRole('button', { name: 'Exclude' }))
    await waitFor(() => expect(posted).toHaveLength(1))
    expect(posted[0]!.url).toContain('/transaction-rules')
    expect(posted[0]!.body).toEqual({ service: '', pattern: 'GET /internal/*' })
  })
})

function showOne(path: string) {
  return render(
    <MemoryRouter initialEntries={[path]}>
      <I18nProvider initial="en">
        <AuthProvider>
          <QueryProvider>
            <Routes>
              <Route path="/transactions/view" element={<TransactionView />} />
            </Routes>
          </QueryProvider>
        </AuthProvider>
      </I18nProvider>
    </MemoryRouter>,
  )
}

const series = {
  service: 'gateway',
  name: 'POST /checkout',
  range: { from: '2026-10-11T10:00:00Z', to: '2026-10-11T11:00:00Z' },
  step_seconds: 300,
  health: checkout.health,
  points: [
    { timestamp: '2026-10-11T10:00:00Z', ...red(500, 10, 300e6), normal: 480, slow: 10, very_slow: 0, stalled: 0, failed: 10 },
    { timestamp: '2026-10-11T10:05:00Z', ...red(500, 140, 1200e6), normal: 320, slow: 20, very_slow: 10, stalled: 10, failed: 140 },
  ],
}

const detail = {
  service: 'gateway',
  name: 'POST /checkout',
  range: series.range,
  sampled: 200,
  hotspots: [
    { service: 'payments', operation: 'SELECT ledger', kind: 'client', backend: 'postgresql', calls: 8000, per_transaction: 40, errors: 0, self_ns: 1, avg_ns: 120e6, share: 0.62 },
  ],
  snapshots: [
    { trace_id: 'abc123', start: '2026-10-11T10:06:00Z', duration_ns: 4e9, span_count: 90, error_count: 2, reason: 'failed' },
  ],
  flow: [
    { from: 'gateway', to: 'checkout', calls: 200, per_transaction: 1, errors: 30, avg_ns: 800e6 },
    { from: 'checkout', to: 'payments', calls: 200, per_transaction: 1, errors: 30, avg_ns: 600e6 },
    { from: 'payments', to: 'postgresql', backend: true, calls: 8000, per_transaction: 40, errors: 0, avg_ns: 3e6 },
  ],
  errors: [
    { service: 'payments', operation: 'POST /charge', type: 'TimeoutError', message: 'deadline exceeded', occurrences: 30, first_seen: '2026-10-11T10:05:00Z', last_seen: '2026-10-11T10:09:00Z', sample_trace: 'abc123' },
  ],
}

describe('one transaction', () => {
  const path = '/transactions/view?range=1h&service=gateway&name=POST+%2Fcheckout'

  it('says why it is red, with the numbers', async () => {
    stub([
      { match: '/transactions/series', body: series },
      { match: '/transactions/detail', body: detail },
      { match: '/transactions', body: { transactions: [checkout] } },
      { match: '/slos', body: { slos: [] } },
    ])
    showOne(path)

    await waitFor(() => expect(screen.getByText(/needs somebody now/)).toBeInTheDocument())
    expect(screen.getByText('15% of calls failed (threshold 10%).')).toBeInTheDocument()
    // The summary was asked for this transaction alone.
    expect(calls.some((url) => url.includes('/transactions?') && url.includes('name=POST'))).toBe(true)
  })

  it('draws its flow, its failures and the traces worth opening', async () => {
    stub([
      { match: '/transactions/series', body: series },
      { match: '/transactions/detail', body: detail },
      { match: '/transactions', body: { transactions: [checkout] } },
      { match: '/slos', body: { slos: [] } },
    ])
    showOne(path)

    await waitFor(() => expect(screen.getByRole('img', { name: /Flow map of 4/ })).toBeInTheDocument())
    expect(screen.getByRole('link', { name: 'Open backend postgresql' })).toHaveAttribute('href', expect.stringMatching(/^\/backends\?.*backend=postgresql/))
    expect(screen.getByText('TimeoutError')).toBeInTheDocument()
    // Forty calls per checkout is a loop, and the table says so.
    expect(screen.getByTitle(/N\+1/)).toHaveTextContent('40.0×')
    expect(screen.getAllByRole('link').some((link) => link.getAttribute('href') === '/traces/abc123')).toBe(true)
  })

  it('offers an objective when none is promised, already filled in', async () => {
    stub([
      { match: '/transactions/series', body: series },
      { match: '/transactions/detail', body: detail },
      { match: '/transactions', body: { transactions: [checkout] } },
      { match: '/slos', body: { slos: [] } },
    ])
    showOne(path)

    const make = await screen.findAllByRole('link', { name: 'Make an objective' })
    const params = new URLSearchParams(make[0]!.getAttribute('href')!.split('?')[1])
    expect(params.get('new')).toBe('transaction')
    expect(params.get('service')).toBe('gateway')
    expect(params.get('operation')).toBe('POST /checkout')
  })

  it('asks for a transaction rather than guessing one', () => {
    stub([])
    showOne('/transactions/view?range=1h')
    expect(screen.getByText('No transaction named')).toBeInTheDocument()
  })
})
