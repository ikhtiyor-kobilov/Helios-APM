import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'

import { AuthProvider } from '../auth/AuthProvider'
import { SLOs, formatObjective, formatPercent } from './SLOs'
import { catalogs } from '../i18n/catalogs'
import { translate } from '../i18n/i18n'
import { optionLabels, pickOption } from '../test/select'

/*
 * The SLO page, through what it is for: ranking promises by what is left of
 * their budget, refusing a latency threshold the counts cannot answer, and
 * showing a burndown whose shape says whether an incident was survived.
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
          permissions: ['slo:read', 'slo:write'],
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

function renderSLOs() {
  return render(
    <MemoryRouter>
      <AuthProvider>
        <SLOs />
      </AuthProvider>
    </MemoryRouter>,
  )
}

function objective(id: number, name: string, remaining: number, extra: Record<string, unknown> = {}) {
  return {
    id,
    name,
    service: 'checkout',
    environment: 'production',
    kind: 'availability',
    objective: 0.999,
    window_days: 30,
    enabled: true,
    budget: {
      total: 1_000_000,
      good: 999_000,
      bad: 1000,
      sli: 0.999,
      allowed: 1000,
      remaining: remaining * 1000,
      remaining_fraction: remaining,
      window_burn_rate: 1 - remaining,
      current_burn_rate: 0.4,
      summary: `${(remaining * 100).toFixed(2)}% of the budget left, burning at 0.4x`,
    },
    ...extra,
  }
}

beforeEach(() => {
  document.cookie = 'helios_csrf=csrf-value'
})

afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

describe('slos', () => {
  it('ranks by budget remaining, not by name', async () => {
    stub([
      {
        match: '/slos',
        method: 'GET',
        body: { slos: [objective(1, 'aaa healthy', 0.9), objective(2, 'zzz nearly gone', 0.05)] },
      },
    ])

    renderSLOs()

    const rows = await screen.findAllByRole('listitem')
    expect(within(rows[0]).getByRole('button', { name: 'zzz nearly gone' })).toBeInTheDocument()
    expect(within(rows[1]).getByRole('button', { name: 'aaa healthy' })).toBeInTheDocument()
  })

  it('shows the budget as a meter, because a percentage of requests hides how much is spent', async () => {
    stub([{ match: '/slos', method: 'GET', body: { slos: [objective(1, 'checkout', 0.25)] } }])

    renderSLOs()

    const meter = await screen.findByRole('meter', { name: 'Error budget remaining' })
    expect(meter).toHaveAttribute('aria-valuenow', '25')
  })

  it('says when the budget runs out at the current rate', async () => {
    stub([
      {
        match: '/slos',
        method: 'GET',
        body: {
          slos: [
            {
              ...objective(1, 'checkout', 0.5),
              budget: {
                ...objective(1, 'checkout', 0.5).budget,
                current_burn_rate: 6,
                exhausted_in: '60h0m0s',
              },
            },
          ],
        },
      },
    ])

    renderSLOs()

    expect(await screen.findByText(/budget gone in 60h0m0s at this rate/)).toBeInTheDocument()
  })

  it('offers latency thresholds as a ladder, because a value off it cannot be counted', async () => {
    stub([{ match: '/slos', method: 'GET', body: { slos: [] } }])

    const user = userEvent.setup()
    renderSLOs()

    await user.click(await screen.findByRole('button', { name: 'New objective' }))
    // The kind's explanation is its option's second line, and a second line is
    // part of the name a screen reader reads out.
    await pickOption('SLI kind', /^Latency/, user)

    const rungs = await optionLabels('Latency threshold', user)
    expect(rungs).toContain('300ms')
    expect(rungs).not.toContain('333ms')
  })

  it('sends a new objective as fractions, not percentages', async () => {
    stub([
      { match: '/slos', method: 'POST', body: { id: 3 } },
      { match: '/slos', method: 'GET', body: { slos: [] } },
    ])

    const user = userEvent.setup()
    renderSLOs()

    await user.click(await screen.findByRole('button', { name: 'New objective' }))
    await user.type(screen.getByLabelText('Objective name'), 'checkout availability')
    await user.type(screen.getByLabelText('Service'), 'checkout')
    await user.click(screen.getByRole('button', { name: 'Add objective' }))

    await waitFor(() => {
      const post = calls.find((call) => call.method === 'POST')
      expect(post?.body).toMatchObject({
        name: 'checkout availability',
        service: 'checkout',
        kind: 'availability',
        objective: 0.999,
        window_days: 30,
      })
    })
  })

  it('asks for the transaction name only when the promise is about one', async () => {
    stub([
      { match: '/slos', method: 'POST', body: { id: 4 } },
      { match: '/slos', method: 'GET', body: { slos: [] } },
    ])

    const user = userEvent.setup()
    renderSLOs()

    await user.click(await screen.findByRole('button', { name: 'New objective' }))
    // A service objective has no transaction to name: the field is not there
    // to be left blank and silently ignored.
    expect(screen.queryByLabelText('Transaction')).not.toBeInTheDocument()

    await pickOption('Promise about', /^A transaction/, user)
    await user.type(screen.getByLabelText('Objective name'), 'checkout completes')
    await user.type(screen.getByLabelText('Service'), 'checkout')
    await user.type(screen.getByLabelText('Transaction'), 'POST /checkout')
    await user.click(screen.getByRole('button', { name: 'Add objective' }))

    await waitFor(() => {
      const post = calls.find((call) => call.method === 'POST')
      expect(post?.body).toMatchObject({
        subject: 'transaction',
        operation: 'POST /checkout',
        service: 'checkout',
      })
    })
  })

  it('opens filled in when a transaction page sends its reader here', async () => {
    stub([
      { match: '/slos', method: 'POST', body: { id: 5 } },
      { match: '/slos', method: 'GET', body: { slos: [] } },
    ])

    const user = userEvent.setup()
    render(
      <MemoryRouter initialEntries={['/slos?new=transaction&service=gateway&operation=POST+%2Fcheckout']}>
        <AuthProvider>
          <SLOs />
        </AuthProvider>
      </MemoryRouter>,
    )

    // No click: the reader already said what they wanted on the page before.
    expect(await screen.findByLabelText('Transaction')).toHaveValue('POST /checkout')
    expect(screen.getByLabelText('Service')).toHaveValue('gateway')
    await user.click(screen.getByRole('button', { name: 'Add objective' }))

    await waitFor(() => {
      const post = calls.find((call) => call.method === 'POST')
      expect(post?.body).toMatchObject({ subject: 'transaction', service: 'gateway', operation: 'POST /checkout' })
    })
  })

  it('says which of two identically named promises is the end-to-end one', async () => {
    stub([
      {
        match: '/slos',
        method: 'GET',
        body: {
          slos: [
            {
              id: 1,
              name: 'checkout',
              service: 'checkout',
              environment: 'production',
              subject: 'transaction',
              operation: 'POST /checkout',
              kind: 'availability',
              objective: 0.999,
              window_days: 30,
              enabled: true,
            },
          ],
        },
      },
    ])

    renderSLOs()

    // The same name, the same target and a different meaning: one is what the
    // customer got, the other one service's share of it.
    expect(await screen.findByText('end to end')).toBeInTheDocument()
  })

  it('draws the burndown only for the objective somebody opens', async () => {
    stub([
      {
        match: '/burndown',
        method: 'GET',
        body: {
          slo: objective(1, 'checkout', 0.5),
          range: { from: '2026-08-05T00:00:00Z', to: '2026-09-04T00:00:00Z' },
          step_seconds: 3600,
          allowed: 1000,
          points: [
            { timestamp: '2026-09-03T00:00:00Z', total: 1000, good: 1000, bad: 0, remaining_fraction: 1 },
            { timestamp: '2026-09-03T01:00:00Z', total: 1000, good: 900, bad: 100, remaining_fraction: 0.5 },
          ],
        },
      },
      { match: '/slos', method: 'GET', body: { slos: [objective(1, 'checkout', 0.5)] } },
    ])

    const user = userEvent.setup()
    renderSLOs()

    await screen.findByRole('button', { name: 'checkout' })
    expect(calls.some((call) => call.url.includes('/burndown'))).toBe(false)

    await user.click(screen.getByRole('button', { name: 'checkout' }))

    expect(await screen.findByText(/1,000 bad requests are allowed/)).toBeInTheDocument()
  })
})

describe('formatting', () => {
  it('drops trailing zeroes so extra digits do not look meaningful', () => {
    expect(formatPercent(0.999, 3)).toBe('99.9%')
    expect(formatPercent(0.9995, 3)).toBe('99.95%')
    expect(formatPercent(1, 1)).toBe('100%')
  })

  it('names the threshold a latency objective promises', () => {
    const latency = {
      id: 1, name: 'x', service: 'checkout', environment: 'production',
      kind: 'latency' as const, latency_threshold_ms: 300, objective: 0.99,
      window_days: 30, enabled: true,
    }
    // Translated through the catalogue like everything else, so it takes a
    // `t`; the English catalogue is what the assertions below read.
    const t = (key: string, params: Record<string, string> = {}) =>
      translate(catalogs, 'en', key, params)

    expect(formatObjective(t, latency)).toBe('99% under 300ms')
    expect(formatObjective(t, { ...latency, latency_threshold_ms: 2000 })).toBe('99% under 2s')
  })
})
