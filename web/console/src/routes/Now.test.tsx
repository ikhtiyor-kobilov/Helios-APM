import { afterEach, describe, expect, it, vi } from 'vitest'
import { render, screen } from '@testing-library/react'
import { MemoryRouter } from 'react-router'

import { AuthProvider } from '../auth/AuthProvider'
import { QueryProvider } from '../state/query'
import { NowBand } from './Now'

/*
 * The band answers one question in four situations: something is wrong, nothing
 * is, the answer cannot be read at all, and one of the three sources is
 * unreadable while the others are fine. The fourth is the one worth a test —
 * a viewer without alert permission must still be told about the open incident.
 */

function jsonResponse(status: number, body: unknown): Response {
  return { ok: status < 400, status, statusText: String(status), json: async () => body } as Response
}

let calls: string[]

function stub(handlers: { match: string; body: unknown; status?: number }[]) {
  calls = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      calls.push(url)
      if (url.includes('/auth/me')) {
        return jsonResponse(200, {
          user: { id: 1, email: 'sre@example.com', display_name: 'sre', role: 'admin', kind: 'user' },
          permissions: ['alerts:read', 'incidents:read', 'slos:read'],
          scope: { mode: 'all', services: [] },
          auth_enabled: true,
        })
      }
      for (const handler of handlers) {
        if (url.includes(handler.match)) return jsonResponse(handler.status ?? 200, handler.body)
      }
      return jsonResponse(404, { error: { code: 'not_found', message: url } })
    }),
  )
}

function renderBand() {
  return render(
    <MemoryRouter>
      <AuthProvider>
        <QueryProvider>
          <NowBand />
        </QueryProvider>
      </AuthProvider>
    </MemoryRouter>,
  )
}

const openIncident = {
  id: 9,
  title: 'checkout is failing',
  status: 'open',
  severity: 'critical',
  service: 'checkout',
  environment: 'production',
  summary: 'errors on every third request',
  started_at: '2026-09-15T14:00:00Z',
  duration_seconds: 300,
  has_snapshot: true,
}

const firingAlert = {
  fingerprint: 'fp-cart',
  rule_id: 8,
  rule: 'Error rate above 5%',
  severity: 'warning',
  service: 'cart',
  environment: 'production',
  phase: 'firing',
  summary: 'error_rate is 7.1% (threshold > 5.0%)',
  value: 0.071,
  since: '2026-09-15T14:02:00Z',
}

afterEach(() => vi.unstubAllGlobals())

describe('the now band', () => {
  it('leads with the incident and links each row at what it is about', async () => {
    stub([
      { match: '/incidents', body: { incidents: [openIncident] } },
      { match: '/alerts', body: { alerts: [firingAlert] } },
      { match: '/slos', body: { slos: [] } },
    ])
    renderBand()

    const rows = await screen.findAllByRole('listitem')
    expect(rows).toHaveLength(2)
    expect(rows[0]).toHaveTextContent('checkout')
    expect(rows[0].querySelector('a')).toHaveAttribute('href', '/incidents/9')
    expect(rows[1]).toHaveTextContent('cart')
    expect(rows[1].querySelector('a')).toHaveAttribute('href', '/services/cart')
  })

  // The limit is applied by the API before this component filters, so asking
  // for every incident would let fifty resolved ones hide the running one.
  it('asks only for incidents that are not over', async () => {
    stub([
      { match: '/incidents', body: { incidents: [] } },
      { match: '/alerts', body: { alerts: [] } },
      { match: '/slos', body: { slos: [] } },
    ])
    renderBand()

    await screen.findByRole('status')
    expect(calls.find((url) => url.includes('/incidents'))).toContain('status=unresolved')
  })

  it('says so plainly when nothing is wrong', async () => {
    stub([
      { match: '/incidents', body: { incidents: [] } },
      { match: '/alerts', body: { alerts: [] } },
      { match: '/slos', body: { slos: [] } },
    ])
    renderBand()

    expect(await screen.findByRole('status')).toHaveTextContent('Nothing is firing')
    expect(screen.queryAllByRole('listitem')).toHaveLength(0)
  })

  // A viewer whose role cannot read alerts still sees the incident. The map
  // settles its overlays for the same reason: one forbidden source must not
  // cost the whole answer.
  it('keeps answering when one source is forbidden', async () => {
    stub([
      { match: '/incidents', body: { incidents: [openIncident] } },
      { match: '/alerts', status: 403, body: { error: { code: 'forbidden', message: 'no' } } },
      { match: '/slos', body: { slos: [] } },
    ])
    renderBand()

    const rows = await screen.findAllByRole('listitem')
    expect(rows).toHaveLength(1)
    expect(rows[0]).toHaveTextContent('checkout is failing')
  })

  it('admits it does not know when every source fails', async () => {
    stub([
      { match: '/incidents', status: 500, body: {} },
      { match: '/alerts', status: 500, body: {} },
      { match: '/slos', status: 500, body: {} },
    ])
    renderBand()

    expect(await screen.findByRole('status')).toHaveTextContent('could not be read')
  })
})
