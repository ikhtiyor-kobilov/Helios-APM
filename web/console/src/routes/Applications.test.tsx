import { render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter, Route, Routes } from 'react-router'

import { Applications } from './Applications'
import { ApplicationView, applicationFlow } from './ApplicationView'
import { AuthProvider } from '../auth/AuthProvider'
import { I18nProvider } from '../i18n/I18nProvider'
import { QueryProvider } from '../state/query'
import type { ApplicationDetail } from '../lib/api'

/*
 * Applications: the estate as its owners describe it, judged by the worst
 * thing its customers are doing in it.
 */

function stub(bodies: { match: string; body: unknown; status?: number }[]) {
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
            permissions: ['telemetry:read', 'services:write'],
            scope: { mode: 'all', services: [] },
            auth_enabled: true,
          }),
        }
      }
      const hit = [...bodies].sort((a, b) => b.match.length - a.match.length).find((b) => url.includes(b.match))
      const status = hit?.status ?? 200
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
  it('shows each application with its verdict, and what is in none', async () => {
    stub([{ match: '/applications', body: { applications: [shop], unassigned: ['cron'] } }])
    render_('/applications?range=1h')

    await waitFor(() => expect(screen.getByRole('heading', { name: 'shop' })).toBeInTheDocument())
    expect(screen.getByText('1 critical')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'cron' })).toHaveAttribute('href', expect.stringContaining('/services/cron'))
    expect(screen.getByRole('link', { name: /shop/ })).toHaveAttribute('href', expect.stringContaining('/applications/shop'))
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
  it('lists its transactions, its tiers and draws its map', async () => {
    stub([{ match: '/applications/shop', body: detail }])
    render_('/applications/shop?range=1h')

    await waitFor(() => expect(screen.getByText('POST /checkout')).toBeInTheDocument())
    expect(screen.getByRole('img', { name: /Flow map of 4/ })).toBeInTheDocument()
    // A neighbour from another application is drawn, and said to be one.
    expect(screen.getByText('other application')).toBeInTheDocument()
    expect(screen.getAllByRole('link', { name: 'checkout' }).length).toBeGreaterThan(0)
  })

  it('charts the application as the sum of its tiers', async () => {
    const urls: string[] = []
    stub([
      { match: '/applications/shop', body: detail },
      {
        match: '/metrics/red',
        body: {
          range: detail.range,
          points: [0, 1].map((index) => ({
            timestamp: `2026-10-11T10:0${index}:00Z`,
            ...red(600, 6),
          })),
        },
      },
    ])
    const fetcher = globalThis.fetch as unknown as ReturnType<typeof vi.fn>
    const inner = fetcher.getMockImplementation()!
    fetcher.mockImplementation(async (input: RequestInfo | URL) => {
      urls.push(String(input))
      return inner(input)
    })
    render_('/applications/shop?range=1h')

    expect(await screen.findByRole('img', { name: 'Calls per second for shop' })).toBeInTheDocument()
    const query = new URL(urls.find((url) => url.includes('/metrics/red'))!, 'http://x').searchParams
    // The same members the application's own numbers add up.
    expect(query.get('services')).toBe('cart,checkout')
    expect(query.has('service')).toBe(false)
  })

  it('says so when the application does not exist', async () => {
    stub([{ match: '/applications/ghost', status: 404, body: { error: { code: 'not_found', message: 'no application ghost' } } }])
    render_('/applications/ghost')
    await waitFor(() => expect(screen.getByText('There is no application called ghost')).toBeInTheDocument())
  })
})

describe('the application flow', () => {
  it('starts where traffic comes in and marks databases and neighbours', () => {
    const flow = applicationFlow(detail)
    // checkout is busiest and nothing inside the shop calls it.
    expect(flow.entry).toBe('checkout')
    expect(flow.external.has('gateway')).toBe(true)
    expect(flow.edges.find((edge) => edge.to === 'postgres')?.backend).toBe(true)
    expect(flow.edges.find((edge) => edge.to === 'cart')?.backend).toBe(false)
  })
})
