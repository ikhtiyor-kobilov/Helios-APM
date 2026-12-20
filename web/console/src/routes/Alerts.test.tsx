import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'

import { AuthProvider } from '../auth/AuthProvider'
import { Alerts } from './Alerts'

/*
 * The alerts page, through the three things it exists to do: put what is firing
 * first, hand the operator the frozen cause without a page change, and let them
 * acknowledge and silence from the same row.
 */

function jsonResponse(status: number, body: unknown): Response {
  return { ok: status < 400, status, statusText: String(status), json: async () => body } as Response
}

let calls: { url: string; method: string; body: unknown }[]

function stub(handlers: { match: string; method?: string; body: unknown; status?: number }[]) {
  calls = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      const method = init?.method ?? 'GET'
      calls.push({ url, method, body: init?.body ? JSON.parse(String(init.body)) : undefined })
      if (url.includes('/auth/me')) {
        return jsonResponse(200, {
          user: { id: 1, email: 'sre@example.com', display_name: 'sre', role: 'admin', kind: 'user' },
          permissions: ['alerts:read', 'alerts:ack', 'alerts:write'],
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

function renderAlerts() {
  return render(
    <MemoryRouter>
      <AuthProvider>
        <Alerts />
      </AuthProvider>
    </MemoryRouter>,
  )
}

const firing = {
  fingerprint: 'fp-checkout',
  rule_id: 7,
  rule: 'checkout p99',
  severity: 'critical',
  service: 'checkout',
  environment: 'production',
  phase: 'firing',
  summary: 'p99 latency is 2.4s, above 1s for 6 minutes',
  value: 2400,
  since: '2026-09-03T09:00:00Z',
  firing_since: '2026-09-03T09:05:00Z',
}

const pending = {
  fingerprint: 'fp-cart',
  rule_id: 8,
  rule: 'cart error rate',
  severity: 'warning',
  service: 'cart',
  environment: 'production',
  phase: 'pending',
  summary: 'error rate is 3%, above 2%',
  value: 0.03,
  since: '2026-09-03T09:08:00Z',
}

beforeEach(() => {
  document.cookie = 'helios_csrf=csrf-value'
})

afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

describe('alerts', () => {
  it("says the summary from its phrase, in the reader's language", async () => {
    const phrased = {
      ...firing,
      summary: 'english the channel sent',
      summary_phrase: {
        key: 'alert.threshold',
        args: { metric: '@alert.metric.error_rate', value: '7.2%', side: '@alert.side.above', threshold: '5%' },
      },
    }
    stub([
      { match: '/alerts', method: 'GET', body: { alerts: [phrased] } },
      { match: '/silences', method: 'GET', body: { silences: [] } },
    ])

    renderAlerts()

    expect(await screen.findByText('Error rate is 7.2% (above the threshold of 5%)')).toBeInTheDocument()
    expect(screen.queryByText('english the channel sent')).not.toBeInTheDocument()
  })

  it('says how long an alert has been firing as a duration, not as a moment', async () => {
    const since = new Date(Date.now() - 2 * 3600 * 1000).toISOString()
    stub([
      { match: '/alerts', method: 'GET', body: { alerts: [{ ...firing, firing_since: since }] } },
      { match: '/silences', method: 'GET', body: { silences: [] } },
    ])

    renderAlerts()

    expect(await screen.findByText('firing for 2h')).toBeInTheDocument()
  })

  it('narrows to a name and pages what is left', async () => {
    const many = Array.from({ length: 30 }, (_, i) => ({
      ...firing,
      fingerprint: `fp-${i}`,
      service: `svc-${String(i + 1).padStart(2, '0')}`,
    }))
    stub([
      { match: '/alerts', method: 'GET', body: { alerts: many } },
      { match: '/silences', method: 'GET', body: { silences: [] } },
    ])

    renderAlerts()

    expect(await screen.findByText('1–25 of 30')).toBeInTheDocument()
    await userEvent.type(screen.getByRole('searchbox'), 'svc-07')

    await waitFor(() => expect(screen.queryByText('1–25 of 30')).not.toBeInTheDocument())
    expect(screen.getAllByRole('listitem')).toHaveLength(1)
  })

  it('puts firing above pending, whatever order the API returned', async () => {
    stub([
      { match: '/alerts', method: 'GET', body: { alerts: [pending, firing] } },
      { match: '/silences', method: 'GET', body: { silences: [] } },
    ])

    renderAlerts()

    const rows = await screen.findAllByRole('listitem')
    expect(within(rows[0]).getByRole('link')).toHaveTextContent('checkout · production')
    expect(within(rows[1]).getByRole('link')).toHaveTextContent('cart · production')
  })

  it('acknowledges from the row and reloads, because the count in the header has to change', async () => {
    stub([
      { match: '/alerts/fp-checkout/ack', method: 'POST', body: { acknowledged_by: 'sre@example.com' } },
      { match: '/alerts', method: 'GET', body: { alerts: [firing] } },
      { match: '/silences', method: 'GET', body: { silences: [] } },
    ])

    const user = userEvent.setup()
    renderAlerts()

    await user.click(await screen.findByRole('button', { name: 'Acknowledge' }))

    await waitFor(() => expect(calls.some((call) => call.method === 'POST' && call.url.includes('/ack'))).toBe(true))
    // Reloaded, rather than patched in place: the evaluator may have moved the
    // alert on since, and the row on screen should be the row in the database.
    await waitFor(() =>
      expect(calls.filter((call) => call.method === 'GET' && call.url.endsWith('/alerts')).length).toBeGreaterThan(1),
    )
  })

  it('fetches the frozen cause only when it is asked for', async () => {
    stub([
      {
        match: '/cause',
        method: 'GET',
        body: {
          symptom: { service: 'checkout', metric: 'latency_p99' },
          range: { from: '2026-09-03T08:00:00Z', to: '2026-09-03T09:05:00Z' },
          step_seconds: 60,
          weights: { correlation: 1, contribution: 1, lead_time: 1 },
          causes: [{ kind: 'service', service: 'payments', hops: 1, score: 0.82, evidence: {}, summary: 'payments p99 rose first', metric: 'latency_p99' }],
          narrative: 'payments slowed 90 seconds before checkout did',
        },
      },
      { match: '/alerts', method: 'GET', body: { alerts: [firing] } },
      { match: '/silences', method: 'GET', body: { silences: [] } },
    ])

    const user = userEvent.setup()
    renderAlerts()

    await screen.findByText(/p99 latency is 2.4s/)
    expect(calls.some((call) => call.url.includes('/cause'))).toBe(false)

    await user.click(screen.getByRole('button', { name: 'Why' }))

    expect(await screen.findByText('payments slowed 90 seconds before checkout did')).toBeInTheDocument()
    expect(screen.getByText(/payments p99 rose first/)).toBeInTheDocument()
  })

  it('says a cause was never recorded rather than showing an empty box', async () => {
    stub([
      // The endpoint answers `{}` for an alert that fired with nothing to
      // analyse — no change log, no downstream.
      { match: '/cause', method: 'GET', body: {} },
      { match: '/alerts', method: 'GET', body: { alerts: [firing] } },
      { match: '/silences', method: 'GET', body: { silences: [] } },
    ])

    const user = userEvent.setup()
    renderAlerts()

    await user.click(await screen.findByRole('button', { name: 'Why' }))

    expect(await screen.findByText('No cause was recorded when this alert fired.')).toBeInTheDocument()
  })

  it('silences the rule rather than the whole service by default, and demands a reason', async () => {
    stub([
      { match: '/alerts', method: 'GET', body: { alerts: [firing] } },
      { match: '/silences', method: 'GET', body: { silences: [] } },
      { match: '/silences', method: 'POST', body: { id: 3, reason: 'deploy', author: 'sre@example.com', starts_at: '', ends_at: '', recurrence: 'none' } },
    ])

    const user = userEvent.setup()
    renderAlerts()

    await user.click(await screen.findByRole('button', { name: 'Silence' }))
    await user.type(screen.getByLabelText('Silence reason'), 'rolling back the deploy')
    await user.click(screen.getByRole('button', { name: 'Silence' }))

    await waitFor(() => {
      const post = calls.find((call) => call.method === 'POST' && call.url.includes('/silences'))
      expect(post?.body).toEqual({ reason: 'rolling back the deploy', minutes: 60, rule_id: 7 })
    })
  })

  it('names the author and the reason in the silence list, not behind a click', async () => {
    stub([
      { match: '/alerts', method: 'GET', body: { alerts: [] } },
      {
        match: '/silences',
        method: 'GET',
        body: {
          silences: [
            {
              id: 4,
              reason: 'nightly batch always spikes',
              author: 'sre@example.com',
              service: 'billing',
              starts_at: '2026-09-03T02:00:00Z',
              ends_at: '2026-09-03T03:00:00Z',
              recurrence: 'weekly',
            },
          ],
        },
      },
    ])

    renderAlerts()

    expect(await screen.findByText('nightly batch always spikes')).toBeInTheDocument()
    expect(screen.getByText('sre@example.com')).toBeInTheDocument()
    expect(screen.getByText('service billing')).toBeInTheDocument()
    expect(screen.getByText(/weekly/)).toBeInTheDocument()
  })

  it('plans a weekly maintenance window that carries its flag and its zone', async () => {
    stub([
      { match: '/alerts', method: 'GET', body: { alerts: [] } },
      { match: '/silences', method: 'GET', body: { silences: [] } },
      { match: '/registry', method: 'GET', body: { services: [{ service: 'orders' }] } },
      { match: '/silences', method: 'POST', body: { id: 5, reason: 'lab', author: 'sre', starts_at: '', ends_at: '', recurrence: 'weekly', maintenance: true } },
    ])

    const user = userEvent.setup()
    renderAlerts()

    await user.click(await screen.findByRole('button', { name: 'Plan maintenance' }))
    await user.type(screen.getByLabelText('Reason'), 'practice lab put away')
    await user.click(await screen.findByRole('combobox', { name: 'Service' }))
    await user.click(screen.getByRole('option', { name: 'orders' }))
    await user.click(screen.getByRole('switch', { name: /Repeat every week/ }))
    await user.click(screen.getByRole('button', { name: 'Plan window' }))

    await waitFor(() => {
      const post = calls.find((call) => call.method === 'POST' && call.url.includes('/silences'))
      expect(post?.body).toMatchObject({
        reason: 'practice lab put away',
        service: 'orders',
        maintenance: true,
        recurrence: 'weekly',
        weekdays: [1, 2, 3, 4, 5],
        daily_start: '22:00',
        daily_end: '08:00',
        time_zone: Intl.DateTimeFormat().resolvedOptions().timeZone,
      })
    })
  })
})
