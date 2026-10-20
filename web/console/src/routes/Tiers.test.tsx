import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter } from 'react-router'

import { Tiers } from './Tiers'
import { AuthProvider } from '../auth/AuthProvider'
import { I18nProvider } from '../i18n/I18nProvider'
import { QueryProvider } from '../state/query'

/*
 * Tiers & nodes: the services with what the console knows about each, and the
 * processes behind the one picked.
 */

const red = { calls: 100, errors: 0, error_rate: 0, calls_per_sec: 1, latency: { p50_ns: 1e6, p95_ns: 2e6, p99_ns: 3e6, max_ns: 4e6 } }

function stub(permissions: string[]) {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      const json = (body: unknown, status = 200) => ({ ok: status < 400, status, statusText: String(status), json: async () => body })
      if (url.includes('/auth/me'))
        return json({
          user: { id: 1, email: 'sre@example.com', display_name: 'sre', role: 'viewer', kind: 'user' },
          permissions,
          scope: { mode: 'all', services: [] },
          auth_enabled: true,
        })
      if (url.includes('/instances'))
        return json({ range: {}, instances: [{ id: 'pod-7', version: '1.4.2', ...red, last_seen: new Date().toISOString() }] })
      if (url.includes('/topology/nodes')) return json({ range: {}, services: { orders: { total: 3, ok: 2, warn: 0, error: 1, critical: 0, idle: 0 } } })
      if (url.includes('/topology'))
        return json({ range: {}, nodes: [], edges: [{ client: 'orders', server: 'postgresql', connection_type: 'db', timeout_rate: 0, ...red }] })
      if (url.includes('/slos')) return json({ slos: [{ id: 1, service: 'orders', budget: { remaining_fraction: 0.25 } }] })
      if (url.includes('/services'))
        return json({
          range: {},
          services: [
            { name: 'orders', environments: ['prod'], versions: ['1.4.2'], last_seen: '', ...red, errors: 1, error_rate: 0.01 },
          ],
        })
      return json({ error: { code: 'not_found', message: url } }, 404)
    }) as unknown as typeof fetch,
  )
}

afterEach(() => vi.unstubAllGlobals())

function show() {
  return render(
    <MemoryRouter initialEntries={['/tiers?range=1h']}>
      <I18nProvider initial="en">
        <AuthProvider>
          <QueryProvider>
            <Tiers />
          </QueryProvider>
        </AuthProvider>
      </I18nProvider>
    </MemoryRouter>,
  )
}

describe('tiers & nodes', () => {
  it('joins nodes, budget and dependencies onto a tier, and opens its nodes when picked', async () => {
    stub(['telemetry:read', 'slo:read'])
    const user = userEvent.setup()
    show()

    const table = await screen.findByRole('table', { name: 'Tiers' })
    await waitFor(() => expect(within(table).getByText('25%')).toBeInTheDocument())
    expect(within(table).getByText('1 failing', { exact: false })).toBeInTheDocument()
    // No incidents:read — the column says unknown, not zero.
    const row = within(table).getByText('orders').closest('tr')!
    expect(within(row).getAllByText('—').length).toBeGreaterThan(0)

    await user.click(row)
    await waitFor(() => expect(screen.getByText('pod-7')).toBeInTheDocument())
    expect(screen.getByText(/the whole pool/)).toBeInTheDocument()
  })
})
