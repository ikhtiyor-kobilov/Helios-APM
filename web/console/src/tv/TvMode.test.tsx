import { afterEach, describe, expect, it, vi } from 'vitest'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, Route, Routes } from 'react-router'

import { AuthProvider } from '../auth/AuthProvider'
import { I18nProvider } from '../i18n/I18nProvider'
import { TvMode } from './TvMode'

function summary(name: string, calls: number, errorRate: number) {
  return {
    name,
    environments: null,
    versions: null,
    last_seen: '2026-12-12T10:00:00Z',
    calls,
    errors: Math.round(calls * errorRate),
    error_rate: errorRate,
    calls_per_sec: calls / 900,
    latency: { p50_ns: 1e6, p95_ns: 5e6, p99_ns: 9e6 },
  }
}

vi.mock('../state/query', async () => {
  const { rangeById } = await import('../lib/timeRange')
  const services = { data: { services: [summary('calm', 9000, 0), summary('burning', 900, 0.4)] }, loading: false }
  return {
    useQueryState: () => ({ services, range: { ...rangeById('15m'), label: 'Last 15 minutes' }, env: '', live: { connected: true } }),
    useWindowResolver: () => () => ({ from: '2026-12-12T09:45:00Z', to: '2026-12-12T10:00:00Z' }),
  }
})

function stub(title = 'Error rate on burning') {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      const body = url.includes('/auth/me')
        ? { user: { id: 1, email: 'a@b.c', role: 'viewer', kind: 'user' }, permissions: ['incidents:read'], scope: { mode: 'all', services: [] }, auth_enabled: true }
        : url.includes('/incidents')
          ? { incidents: [{ id: 3, title, severity: 'critical', status: 'open', started_at: '2026-12-12T09:50:00Z' }] }
          : { range: { from: '', to: '' }, step_seconds: 30, trends: [] }
      return { ok: true, status: 200, statusText: '200', json: async () => body } as Response
    }),
  )
}

afterEach(() => vi.unstubAllGlobals())

describe('TvMode', () => {
  it('puts the burning service first, counts it, lists the open incident, and leaves on Escape', async () => {
    stub()
    render(
      <MemoryRouter initialEntries={['/tv?range=15m']}>
        <I18nProvider initial="en">
          <AuthProvider>
            <Routes>
              <Route path="/tv" element={<TvMode />} />
              <Route path="/" element={<p>home</p>} />
            </Routes>
          </AuthProvider>
        </I18nProvider>
      </MemoryRouter>,
    )
    expect(screen.getByRole('heading', { level: 1, name: 'Wall display' })).toBeInTheDocument()
    expect(document.title).toBe('Wall display · SIRIUS')
    const tiles = screen.getAllByRole('listitem').filter((item) => item.classList.contains('tv-tile'))
    expect(within(tiles[0]!).getByText('burning')).toBeInTheDocument()
    expect(within(tiles[1]!).getByText('calm')).toBeInTheDocument()
    expect(screen.getByText('unhealthy').previousSibling).toHaveTextContent('1')
    expect(await screen.findByText('Error rate on burning')).toBeInTheDocument()

    await userEvent.keyboard('{Escape}')
    await waitFor(() => expect(screen.getByText('home')).toBeInTheDocument())
  })

  it("says an automatic rule's name in the reader's language", async () => {
    // The provisioned rules are stored in English; a wall in uz showed
    // "No telemetry" beside an otherwise Uzbek screen.
    stub('No telemetry')
    render(
      <MemoryRouter initialEntries={['/tv?range=15m']}>
        <I18nProvider initial="uz">
          <AuthProvider>
            <Routes>
              <Route path="/tv" element={<TvMode />} />
            </Routes>
          </AuthProvider>
        </I18nProvider>
      </MemoryRouter>,
    )
    expect(await screen.findByText('Telemetriya kelmayapti')).toBeInTheDocument()
    expect(screen.queryByText('No telemetry')).not.toBeInTheDocument()
  })
})
