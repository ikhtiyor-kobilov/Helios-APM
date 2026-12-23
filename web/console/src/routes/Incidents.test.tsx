import { afterEach, describe, expect, it, vi } from 'vitest'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, Route, Routes } from 'react-router'

import { AuthProvider } from '../auth/AuthProvider'
import { QueryProvider } from '../state/query'
import { Incidents } from './Incidents'
import { formatDuration } from '../lib/format'
import { IncidentDetail } from './IncidentDetail'

/*
 * The incident pages, through what they are for: a list somebody triages from,
 * a page that takes an acknowledgement and a comment in one click each, and a
 * postmortem that reads correctly to somebody who was asleep.
 */

function jsonResponse(status: number, body: unknown): Response {
  return { ok: status < 400, status, statusText: String(status), json: async () => body } as Response
}

let calls: { url: string; method: string; body: unknown }[]

function stub(
  handlers: { match: string; method?: string; body: unknown; status?: number }[],
  permissions = ['incidents:read', 'incidents:write'],
) {
  calls = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      const method = init?.method ?? 'GET'
      calls.push({ url, method, body: init?.body ? JSON.parse(String(init.body)) : undefined })
      if (url.includes('/auth/me')) {
        return jsonResponse(200, {
          user: { id: 1, email: 'sre@example.com', display_name: 'sre', role: 'editor', kind: 'user' },
          permissions,
          scope: { mode: 'all', services: [] },
          auth_enabled: true,
        })
      }
      for (const handler of handlers) {
        if (url.includes(handler.match) && (!handler.method || handler.method === method)) {
          return jsonResponse(handler.status ?? 200, handler.body)
        }
      }
      return jsonResponse(404, { error: { code: 'not_found', message: url } })
    }),
  )
}

function incident(id: number, overrides: Record<string, unknown> = {}) {
  return {
    id,
    title: `incident ${id}`,
    status: 'open',
    severity: 'critical',
    service: 'checkout',
    environment: 'production',
    started_at: new Date(Date.now() - 30 * 60_000).toISOString(),
    duration_seconds: 1800,
    has_snapshot: false,
    ...overrides,
  }
}

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('the incident list', () => {
  it('asks for the unresolved three until told otherwise', async () => {
    stub([{ match: '/incidents', body: { incidents: [incident(1)] } }])
    render(
      <MemoryRouter>
        <AuthProvider>
          <QueryProvider>
            <Incidents />
          </QueryProvider>
        </AuthProvider>
      </MemoryRouter>,
    )

    await screen.findByText('incident 1')
    const listCalls = calls.filter((call) => call.url.includes('/incidents'))
    expect(listCalls[0]?.url).toContain('status=unresolved')

    await userEvent.click(screen.getByLabelText('Include resolved'))
    await waitFor(() => {
      const later = calls.filter((call) => call.url.includes('/incidents'))
      expect(later[later.length - 1]?.url).not.toContain('status=')
    })
  })

  it('names the incidents nobody owns', async () => {
    stub([
      {
        match: '/incidents',
        body: { incidents: [incident(1), incident(2, { assignee: 'ikhtiyor' })] },
      },
    ])
    render(
      <MemoryRouter>
        <AuthProvider>
          <QueryProvider>
            <Incidents />
          </QueryProvider>
        </AuthProvider>
      </MemoryRouter>,
    )

    // One of the two is owned, so exactly one is the state worth surfacing.
    // The count is in the header, which renders before the list arrives, so
    // this waits for the number rather than for the element.
    await waitFor(() =>
      expect(screen.getByTitle('Open and nobody is named')).toHaveTextContent('1 unowned'),
    )
  })

  it('hides declaring from a viewer who could not do it', async () => {
    stub([{ match: '/incidents', body: { incidents: [] } }], ['incidents:read'])
    render(
      <MemoryRouter>
        <AuthProvider>
          <QueryProvider>
            <Incidents />
          </QueryProvider>
        </AuthProvider>
      </MemoryRouter>,
    )

    await screen.findByText('No incident is open')
    expect(screen.queryByRole('button', { name: 'Declare incident' })).toBeNull()
  })

  it('declares one by hand', async () => {
    stub([
      { match: '/incidents', method: 'POST', body: incident(9), status: 201 },
      { match: '/incidents', body: { incidents: [] } },
    ])
    render(
      <MemoryRouter>
        <AuthProvider>
          <QueryProvider>
            <Incidents />
          </QueryProvider>
        </AuthProvider>
      </MemoryRouter>,
    )

    await userEvent.click(await screen.findByRole('button', { name: 'Declare incident' }))
    await userEvent.type(screen.getByLabelText('Title'), 'payments is refusing cards')
    await userEvent.click(screen.getByRole('button', { name: 'Declare' }))

    await waitFor(() => {
      const post = calls.find((call) => call.method === 'POST')
      expect(post?.body).toMatchObject({ title: 'payments is refusing cards', severity: 'critical' })
    })
  })
})

describe('one incident', () => {
  function renderDetail() {
    return render(
      <MemoryRouter initialEntries={['/incidents/1']}>
        <AuthProvider>
          <Routes>
            <Route path="/incidents/:id" element={<IncidentDetail />} />
          </Routes>
        </AuthProvider>
      </MemoryRouter>,
    )
  }

  it('offers the one move that comes next, not four radio buttons', async () => {
    stub([
      { match: '/incidents/1/timeline', body: { events: [] } },
      { match: '/incidents/1', method: 'PATCH', body: incident(1, { status: 'acknowledged' }) },
      { match: '/incidents/1', body: incident(1) },
    ])
    renderDetail()

    await userEvent.click(await screen.findByRole('button', { name: 'Acknowledge' }))
    await waitFor(() => {
      const patch = calls.find((call) => call.method === 'PATCH')
      expect(patch?.body).toEqual({ status: 'acknowledged' })
    })
  })

  it('links the affected service to its dashboard', async () => {
    stub([
      { match: '/incidents/1/timeline', body: { events: [] } },
      { match: '/incidents/1', body: incident(1) },
    ])
    renderDetail()

    const link = await screen.findByRole('link', { name: 'checkout · production' })
    expect(link.getAttribute('href')).toBe('/services/checkout')
  })

  it('shows what is still worse after the fix, with both numbers', async () => {
    const red = (error_rate: number, p95: number) => ({ calls: 900, errors: 0, error_rate, calls_per_sec: 1, latency: { p50_ns: 0, p95_ns: p95, p99_ns: 0 } })
    stub([
      { match: '/incidents/1/timeline', body: { events: [] } },
      {
        match: '/incidents/1/recovery',
        body: {
          state: 'not_recovered',
          before: { from: '2026-12-23T08:50:00Z', to: '2026-12-23T09:50:00Z' },
          after: { from: '2026-12-23T10:41:00Z', to: '2026-12-23T11:11:00Z' },
          operations: [
            { name: 'POST /pay', verdict: 'regressed', base: red(0.001, 8e7), target: red(0.001, 2.4e8) },
            { name: 'GET /cart', verdict: 'unchanged', base: red(0, 1e7), target: red(0, 1e7) },
          ],
        },
      },
      { match: '/incidents/1', body: incident(1, { status: 'resolved', resolved_at: '2026-12-23T10:40:00Z' }) },
    ])
    renderDetail()

    const row = (await screen.findByRole('rowheader', { name: 'POST /pay' })).closest('tr')
    expect(row).toHaveTextContent('80 ms → 240 ms')
    expect(screen.queryByText('GET /cart')).toBeNull()
  })

  it('does not ask whether a fix worked while the incident is open', async () => {
    stub([
      { match: '/incidents/1/timeline', body: { events: [] } },
      { match: '/incidents/1', body: incident(1) },
    ])
    renderDetail()
    await screen.findByRole('button', { name: 'Acknowledge' })
    expect(calls.some((call) => call.url.includes('/recovery'))).toBe(false)
  })

  it('offers to reopen a resolved incident, because a problem that returns is the same problem', async () => {
    stub([
      { match: '/incidents/1/timeline', body: { events: [] } },
      { match: '/incidents/1', body: incident(1, { status: 'resolved', resolved_at: new Date().toISOString() }) },
    ])
    renderDetail()

    expect(await screen.findByRole('button', { name: 'Reopen' })).toBeTruthy()
  })

  it('answers "what happened" with the measurement that opened it when no cause is named', async () => {
    stub([
      {
        match: '/incidents/1/timeline',
        body: {
          events: [
            { id: 2, kind: 'status', actor: 'helios', text: 'the alert recovered, so the incident was resolved', occurred_at: '2026-11-27T05:09:11Z' },
            { id: 1, kind: 'detected', actor: 'helios', text: 'p99 latency is 45.1 ms, usually 17.9 ms at this time (3.9σ)', occurred_at: '2026-11-27T05:07:41Z' },
          ],
        },
      },
      {
        match: '/incidents/1/investigation',
        body: {
          incident_id: 1,
          range: { from: '2026-11-27T04:52:00Z', to: '2026-11-27T05:10:00Z' },
          engine: 'deterministic-v1',
          source: 'worker',
          computed_at: '2026-11-27T05:10:00Z',
          certainty: { level: 'insufficient', reason: 'The strongest candidate is checkout, but it scores only 31/100.' },
          candidates: [],
          weights: {},
          explanation: { subject: 'checkout', reasons: [], summary: 'the strongest evidence points to checkout (score 31/100)' },
          causal_graph: { events: [], edges: [], chain: [] },
          blast_radius: { services: ['checkout'], endpoints: [], dependencies: [], service_count: 1, endpoint_count: 0, trace_count: 0, request_count: 0, error_count: 0, timeout_count: 0, summary: '1 service and 0 endpoints' },
          severity: { level: 'warning', score: 30, factors: [], summary: '' },
          timeline: [],
          issues: [],
          anomalies: [],
          deployments: [],
          playbooks: [],
        },
      },
      { match: '/incidents/1', body: incident(1) },
    ])
    renderDetail()

    const card = await screen.findByRole('region', { name: 'The answer' })
    expect(card).toHaveTextContent('p99 latency is 45.1 ms, usually 17.9 ms at this time (3.9σ)')
    expect(card).toHaveTextContent('Too little evidence to name a cause.')
  })

  it('posts a comment onto the timeline', async () => {
    stub([
      { match: '/incidents/1/comments', method: 'POST', body: { id: 2, kind: 'comment' }, status: 201 },
      { match: '/incidents/1/timeline', body: { events: [] } },
      { match: '/incidents/1', body: incident(1) },
    ])
    renderDetail()

    await userEvent.type(await screen.findByLabelText('Add a note to the timeline'), 'rolled back to v41')
    await userEvent.click(screen.getByRole('button', { name: 'Comment' }))

    await waitFor(() => {
      const post = calls.find((call) => call.url.includes('/comments'))
      expect(post?.body).toEqual({ text: 'rolled back to v41' })
    })
  })

  it('shows the analysis frozen at detection', async () => {
    stub([
      { match: '/incidents/1/timeline', body: { events: [] } },
      {
        match: '/incidents/1',
        body: incident(1, {
          has_snapshot: true,
          rca_snapshot: {
            narrative: 'payments slowed first',
            causes: [{ kind: 'service', service: 'payments', score: 0.82, summary: 'payments p99 moved first' }],
          },
        }),
      },
    ])
    renderDetail()

    expect(await screen.findByText('payments slowed first')).toBeTruthy()
    expect(screen.getByText('payments p99 moved first')).toBeTruthy()
  })

  it('renders the postmortem only when it is asked for', async () => {
    stub([
      { match: '/incidents/1/postmortem', body: { markdown: '# incident 1\n\n## Impact' } },
      { match: '/incidents/1/timeline', body: { events: [] } },
      { match: '/incidents/1', body: incident(1) },
    ])
    renderDetail()

    await screen.findByRole('button', { name: 'Preview postmortem' })
    expect(calls.some((call) => call.url.includes('/postmortem'))).toBe(false)

    await userEvent.click(screen.getByRole('button', { name: 'Preview postmortem' }))
    expect(await screen.findByText(/# incident 1/)).toBeTruthy()
    // The download is a plain link to the same endpoint, so the browser saves
    // it without the console holding the document in memory.
    expect(screen.getByRole('link', { name: 'Download' })).toHaveAttribute(
      'href',
      '/api/v1/incidents/1/postmortem',
    )
  })

  it('shows a viewer the write-up without a form they cannot submit', async () => {
    stub(
      [
        { match: '/incidents/1/timeline', body: { events: [] } },
        { match: '/incidents/1', body: incident(1, { impact: '8% of checkouts failed' }) },
      ],
      ['incidents:read'],
    )
    renderDetail()

    expect(await screen.findByText('8% of checkouts failed')).toBeTruthy()
    expect(screen.queryByRole('button', { name: 'Save' })).toBeNull()
    expect(screen.queryByLabelText('Add a note to the timeline')).toBeNull()
  })
})

describe('formatDuration', () => {
  it('is readable at every scale an outage reaches', () => {
    expect(formatDuration(42)).toBe('42s')
    expect(formatDuration(600)).toBe('10m')
    expect(formatDuration(3 * 3600 + 900)).toBe('3h 15m')
    expect(formatDuration(2 * 86_400)).toBe('2d')
  })
})
