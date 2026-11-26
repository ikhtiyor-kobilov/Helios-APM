import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter, Route, Routes } from 'react-router'

import { Applications } from './Applications'
import { ApplicationView } from './ApplicationView'
import { AuthProvider } from '../auth/AuthProvider'
import { I18nProvider } from '../i18n/I18nProvider'
import { QueryProvider } from '../state/query'
import type { ApplicationDetail } from '../lib/api'

/*
 * Applications: the estate as its owners describe it, judged by the worst
 * thing its customers are doing in it.
 */

function stub(bodies: { match: string; body: unknown; status?: number }[], permissions = ['telemetry:read', 'services:write']) {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      if (url.includes('/auth/me')) {
        return {
          ok: true,
          status: 200,
          statusText: '200',
          json: async () => ({
            user: { id: 1, email: 'sre@example.com', display_name: 'sre', role: 'admin', kind: 'user' },
            permissions,
            scope: { mode: 'all', services: [] },
            auth_enabled: true,
          }),
        }
      }
      const hit = [...bodies].sort((a, b) => b.match.length - a.match.length).find((b) => url.includes(b.match))
      const status = hit ? (hit.status ?? 200) : 404
      return {
        ok: status < 400,
        status,
        statusText: String(status),
        json: async () => hit?.body ?? { error: { code: 'not_found', message: url } },
      }
    }) as unknown as typeof fetch,
  )
}

afterEach(() => vi.unstubAllGlobals())

const red = (calls: number, errors: number) => ({
  calls,
  errors,
  error_rate: errors / calls,
  calls_per_sec: calls / 3600,
  latency: { p50_ns: 2e6, p95_ns: 9e6, p99_ns: 20e6 },
})

const shop = {
  name: 'shop',
  services: ['cart', 'checkout'],
  calls: 1000,
  errors: 150,
  error_rate: 0.15,
  calls_per_sec: 0.28,
  transactions: { critical: 1, warning: 0, normal: 3, unknown: 0 },
  status: { level: 'critical', reasons: [{ code: 'errors', level: 'critical', value: 0.15, threshold: 0.1 }] },
}

function render_(path: string) {
  return render(
    <MemoryRouter initialEntries={[path]}>
      <I18nProvider initial="en">
        <AuthProvider>
          <QueryProvider>
            <Routes>
              <Route path="/applications" element={<Applications />} />
              <Route path="/applications/:name" element={<ApplicationView />} />
            </Routes>
          </QueryProvider>
        </AuthProvider>
      </I18nProvider>
    </MemoryRouter>,
  )
}

describe('the applications page', () => {
  it('shows each application with its verdict, and sends the unfiled to the registry', async () => {
    stub([{ match: '/applications', body: { applications: [shop], unassigned: ['cron'] } }])
    render_('/applications?range=1h')

    await waitFor(() => expect(screen.getByRole('heading', { name: 'shop' })).toBeInTheDocument())
    expect(screen.getByText('1 critical')).toBeInTheDocument()
    // A host's stray containers do not get a wall on this page; the registry
    // lists them, and the button opens it on exactly those.
    expect(screen.queryByRole('link', { name: 'cron' })).not.toBeInTheDocument()
    expect(screen.queryByText('Not in any application')).not.toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'File services' })).toHaveAttribute('href', '/admin/registry?unfiled=1')
    expect(screen.getByText('1 application')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: /shop/ })).toHaveAttribute('href', expect.stringContaining('/applications/shop'))
  })

  it('pages the cards, worst first on page one, and remembers the page in the URL', async () => {
    const many = Array.from({ length: 30 }, (_, i) => ({ ...shop, name: `app-${String(i + 1).padStart(2, '0')}` }))
    stub([{ match: '/applications', body: { applications: many, unassigned: [] } }])
    render_('/applications?range=1h')

    await waitFor(() => expect(screen.getByRole('heading', { name: 'app-01' })).toBeInTheDocument())
    expect(screen.getAllByRole('heading', { level: 2 })).toHaveLength(12)
    await userEvent.click(screen.getByRole('button', { name: 'Page 3' }))
    expect(screen.getAllByRole('heading', { level: 2 })).toHaveLength(6)
    expect(screen.getByRole('heading', { name: 'app-30' })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: /app-30/ })).toHaveAttribute('href', expect.stringContaining('page=3'))
  })

  it('carries incidents and the last deploy, and reads as a table', async () => {
    stub(
      [
        { match: '/applications', body: { applications: [shop], unassigned: [] } },
        { match: '/incidents', body: { incidents: [{ id: 9, service: 'checkout', status: 'open' }] } },
        { match: '/changes', body: { changes: [{ id: 4, kind: 'deploy', service: 'cart', occurred_at: new Date().toISOString(), verdict: { verdict: 'regressed' } }] } },
      ],
      ['telemetry:read', 'incidents:read'],
    )
    render_('/applications?range=1h')

    await waitFor(() => expect(screen.getByText('1 open incident')).toBeInTheDocument())
    expect(screen.getByText(/deployed .* \(cart\)/)).toBeInTheDocument()

    await userEvent.click(screen.getByRole('button', { name: 'Table' }))
    await screen.findByRole('table', { name: 'Applications' })
    expect(screen.getByRole('button', { name: 'Table' })).toHaveAttribute('aria-pressed', 'true')
  })

  // prod, uz: "0 ta ilova" stood in the header while the list was still on
  // its way. A count is drawn once there is something counted.
  it('gives no count before the list has arrived', async () => {
    stub([{ match: '/applications', body: { applications: [shop], unassigned: [] } }])
    const answered = vi.mocked(fetch).getMockImplementation()!
    vi.mocked(fetch).mockImplementation((input, init) =>
      String(input).includes('/applications') ? new Promise(() => {}) : answered(input, init),
    )
    render_('/applications')

    await waitFor(() => expect(screen.getByRole('heading', { name: 'Applications' })).toBeInTheDocument())
    expect(screen.queryByText(/0 applications/)).not.toBeInTheDocument()
  })

  // prod Runbook card: "4 tiers" while two of them (backup, db) took no
  // requests; the application page already said "4 tiers, 2 with requests".
  it('counts on a card the tiers that took requests, as the application page does', async () => {
    const now = Date.now()
    const point = (calls: number, ago: number) => ({ timestamp: new Date(now - ago).toISOString(), calls, errors: 0, p95_ns: 1e6 })
    stub([
      { match: '/applications', body: { applications: [shop], unassigned: [] } },
      {
        match: '/service-trends',
        body: {
          range: { from: new Date(now - 3600e3).toISOString(), to: new Date(now).toISOString() },
          step_seconds: 120,
          trends: [
            { service: 'cart', points: [point(4, 240e3), point(6, 120e3)] },
            { service: 'checkout', points: [point(0, 240e3)] },
          ],
        },
      },
    ])
    render_('/applications?range=1h')

    const count = await screen.findByText('2 tiers, 1 with requests in this window')
    expect(count).toHaveAttribute('title', 'No requests: checkout')
  })

  it('says how to make one when there are none', async () => {
    stub([{ match: '/applications', body: { applications: [], unassigned: [] } }])
    render_('/applications')
    await waitFor(() => expect(screen.getByText('No applications yet')).toBeInTheDocument())
  })
})

const detail: ApplicationDetail = {
  ...(shop as unknown as ApplicationDetail),
  range: { from: '2026-10-11T10:00:00Z', to: '2026-10-11T11:00:00Z' },
  tiers: [
    { name: 'checkout', environments: null, versions: null, last_seen: '2026-10-11T11:00:00Z', ...red(900, 140) },
    { name: 'cart', environments: null, versions: null, last_seen: '2026-10-11T11:00:00Z', ...red(100, 10) },
  ],
  business_transactions: [
    { service: 'checkout', name: 'POST /checkout', ...red(900, 140), status: { level: 'critical' } },
  ],
  nodes: [
    { name: 'gateway', kind: 'service', environments: null, versions: null, last_seen: '', ...red(1, 0) },
    { name: 'checkout', kind: 'service', environments: null, versions: null, last_seen: '', ...red(1, 0) },
    { name: 'cart', kind: 'service', environments: null, versions: null, last_seen: '', ...red(1, 0) },
    { name: 'postgres', kind: 'infrastructure', environments: null, versions: null, last_seen: '', ...red(1, 0) },
  ],
  edges: [
    { client: 'gateway', server: 'checkout', connection_type: 'http', timeout_rate: 0, ...red(900, 0) },
    { client: 'checkout', server: 'cart', connection_type: 'http', timeout_rate: 0, ...red(100, 0) },
    { client: 'cart', server: 'postgres', connection_type: 'db', timeout_rate: 0, ...red(400, 0) },
  ],
}

describe('one application', () => {
  it('draws its map, its transactions and its tiers, each on its own tab', async () => {
    stub([{ match: '/applications/shop', body: detail }])
    render_('/applications/shop?range=1h')

    // Every node of its part of the map is a card, neighbours and databases too.
    await waitFor(() => expect(screen.getByRole('button', { name: /^checkout:/ })).toBeInTheDocument())
    for (const name of ['gateway', 'checkout', 'cart', 'postgres']) {
      expect(screen.getByRole('button', { name: new RegExp(`^${name}:`) })).toBeInTheDocument()
    }
    await userEvent.click(screen.getByRole('tab', { name: /Business transactions/ }))
    expect(await screen.findByText('POST /checkout')).toBeInTheDocument()
    await userEvent.click(screen.getByRole('tab', { name: /Tiers/ }))
    expect(screen.getAllByRole('link', { name: 'checkout' }).length).toBeGreaterThan(0)
  })

  // prod Runbook: the header said "4 tiers", the Tiers tab 2. Both were
  // right: two members (a backup job, a database container) sent no requests
  // in the window. The header now says which count is which.
  it('says how many of its tiers had requests, and names the quiet ones', async () => {
    stub([{ match: '/applications/shop', body: { ...detail, services: ['cart', 'checkout', 'nightly-backup'] } }])
    render_('/applications/shop?range=1h')

    const count = await screen.findByText('3 tiers, 2 with requests in this window')
    expect(count).toHaveAttribute('title', 'No requests: nightly-backup')
  })

  it('reads the requests entering it, and a tier’s own once one is picked', async () => {
    const urls: string[] = []
    stub([{ match: '/applications/shop', body: detail }])
    const fetcher = globalThis.fetch as unknown as ReturnType<typeof vi.fn>
    const inner = fetcher.getMockImplementation()!
    fetcher.mockImplementation(async (input: RequestInfo | URL) => {
      urls.push(String(input))
      return inner(input)
    })
    render_('/applications/shop?range=1h')

    await waitFor(() => expect(urls.some((url) => url.includes('/requests/summary'))).toBe(true))
    const first = new URL(urls.find((url) => url.includes('/requests/summary'))!, 'http://x').searchParams
    // The same members the application's own numbers add up, counted once.
    expect(first.get('services')).toBe('cart,checkout')
    expect(first.get('entry')).toBe('1')

    await userEvent.click(screen.getByRole('button', { name: /^cart:/ }))
    await waitFor(() =>
      expect(
        urls.some((url) => {
          const q = new URL(url, 'http://x').searchParams
          return url.includes('/requests/summary') && q.get('services') === 'cart' && !q.has('entry')
        }),
      ).toBe(true),
    )
  })

  it('says so when the application does not exist', async () => {
    stub([{ match: '/applications/ghost', status: 404, body: { error: { code: 'not_found', message: 'no application ghost' } } }])
    render_('/applications/ghost')
    await waitFor(() => expect(screen.getByText('There is no application called ghost')).toBeInTheDocument())
  })
})
