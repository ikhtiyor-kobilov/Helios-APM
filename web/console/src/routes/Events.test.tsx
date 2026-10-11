import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter, Route, Routes } from 'react-router'

import { Events } from './Events'
import { AuthProvider } from '../auth/AuthProvider'
import { I18nProvider } from '../i18n/I18nProvider'
import { QueryProvider } from '../state/query'

/*
 * The event stream: four sources on one list, a source that fails left out and
 * named, and an anomaly said in the reader's units rather than in nanoseconds.
 */

const minutesAgo = (n: number) => new Date(Date.now() - n * 60_000).toISOString()

function stub(fail: string[] = []) {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      const respond = (body: unknown, status = 200) => ({
        ok: status < 400,
        status,
        statusText: String(status),
        json: async () => body,
      })
      if (fail.some((name) => url.includes(name))) return respond({ error: { code: 'internal', message: 'down' } }, 500)
      if (url.includes('/auth/me')) {
        return respond({
          user: { id: 1, email: 'sre@example.com', display_name: 'sre', role: 'admin', kind: 'user' },
          permissions: ['telemetry:read', 'alerts:read', 'incidents:read', 'changes:read'],
          scope: { mode: 'all', services: [] },
          auth_enabled: true,
        })
      }
      if (url.includes('/changes')) {
        return respond({
          changes: [{ id: 4, kind: 'deploy', service: 'checkout', environment: 'production', version: '2.15.0', occurred_at: minutesAgo(9) }],
        })
      }
      if (url.includes('/alerts')) {
        return respond({
          alerts: [{ fingerprint: 'f1', rule_id: 1, rule: 'checkout p99', severity: 'critical', service: 'checkout', phase: 'firing', summary: 'slow', value: 1, since: minutesAgo(5), firing_since: minutesAgo(5) }],
        })
      }
      if (url.includes('/incidents')) return respond({ incidents: [] })
      if (url.includes('/anomalies')) {
        return respond({
          anomalies: [{ subject: 'checkout', service: 'checkout', metric: 'latency_p99', kind: 'latency', timestamp: minutesAgo(7), baseline: 100e6, current: 340e6, deviation: 5, unit: 'ns', detector: 'mad', severity: 'high', summary: 'checkout latency_p99 is 340000000' }],
        })
      }
      return respond({})
    }) as unknown as typeof fetch,
  )
}

afterEach(() => vi.unstubAllGlobals())

function show(path = '/events?range=1h') {
  return render(
    <MemoryRouter initialEntries={[path]}>
      <I18nProvider initial="en">
        <AuthProvider>
          <QueryProvider>
            <Routes>
              <Route path="/events" element={<Events />} />
            </Routes>
          </QueryProvider>
        </AuthProvider>
      </I18nProvider>
    </MemoryRouter>,
  )
}

describe('the event stream', () => {
  it('lists every source newest first, with the anomaly in milliseconds', async () => {
    stub()
    show()
    await waitFor(() => expect(screen.getByText('checkout p99')).toBeInTheDocument())

    const rows = screen.getAllByRole('listitem')
    expect(within(rows[0]!).getByText('Alert')).toBeInTheDocument()
    expect(within(rows[1]!).getByText(/p99 latency 340 ms, 3\.4× its baseline of 100 ms/)).toBeInTheDocument()
    expect(within(rows[2]!).getByText('Deploy')).toBeInTheDocument()
    expect(screen.queryByText(/340000000/)).not.toBeInTheDocument()
  })

  it('filters by type', async () => {
    stub()
    show()
    await waitFor(() => expect(screen.getByText('checkout p99')).toBeInTheDocument())
    await userEvent.click(screen.getByRole('button', { name: /Deploys/ }))
    expect(screen.queryByText('checkout p99')).not.toBeInTheDocument()
    expect(screen.getAllByRole('listitem')).toHaveLength(1)
  })

  it('names a source that could not be read instead of looking quiet', async () => {
    stub(['/anomalies'])
    show()
    await waitFor(() => expect(screen.getByText('checkout p99')).toBeInTheDocument())
    expect(screen.getByText('Not included, because they could not be read: anomalies.')).toBeInTheDocument()
  })
})
