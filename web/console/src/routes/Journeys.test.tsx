import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router'

import { Journeys } from './Journeys'
import { AuthProvider } from '../auth/AuthProvider'
import { I18nProvider } from '../i18n/I18nProvider'
import { QueryProvider } from '../state/query'
import { ToastProvider } from '../ui/Toast'
import type { Funnel, Journey } from '../lib/api'

/*
 * Business journeys: define transactions in order, read who made it through.
 */

const buy: Journey = {
  id: 1,
  name: 'Buy',
  window_minutes: 30,
  note: '',
  created_at: '',
  steps: [
    { service: 'web', transaction: 'GET /cart' },
    { service: 'api', transaction: 'POST /checkout/{id}' },
    { service: 'api', transaction: 'POST /pay' },
  ],
}

const funnel: Funnel = {
  journey: buy,
  range: { from: '', to: '' },
  identified: 400,
  calls: 410,
  steps: [
    { ...buy.steps[0]!, users: 400, conversion: 1, overall: 1 },
    { ...buy.steps[1]!, users: 100, conversion: 0.25, overall: 0.25 },
    { ...buy.steps[2]!, users: 80, conversion: 0.8, overall: 0.2 },
  ],
}

let calls: { url: string; method: string; body: unknown }[] = []

function stub(opts: { journeys: Journey[]; funnel?: Funnel }) {
  calls = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      const method = init?.method ?? 'GET'
      const body = init?.body ? JSON.parse(String(init.body)) : undefined
      calls.push({ url, method, body })
      const json = (status: number, payload: unknown) =>
        ({ ok: status < 400, status, statusText: String(status), json: async () => payload }) as Response
      if (url.includes('/auth/me')) {
        return json(200, {
          user: { id: 1, email: 'sre@example.com', display_name: 'sre', role: 'admin', kind: 'user' },
          permissions: ['telemetry:read', 'services:write'],
          scope: { mode: 'all', services: [] },
          auth_enabled: true,
        })
      }
      if (url.includes('/funnel')) return json(200, opts.funnel)
      if (url.includes('/journeys') && method === 'POST') return json(201, { id: 9, ...body })
      if (url.includes('/journeys')) return json(200, { journeys: opts.journeys })
      if (url.includes('/transactions')) {
        return json(200, {
          range: { from: '', to: '' },
          transactions: [
            { service: 'web', name: 'GET /cart', calls: 1, errors: 0, error_rate: 0, calls_per_sec: 0, latency: { p50_ns: 0, p95_ns: 0, p99_ns: 0 } },
            { service: 'api', name: 'POST /pay', calls: 1, errors: 0, error_rate: 0, calls_per_sec: 0, latency: { p50_ns: 0, p95_ns: 0, p99_ns: 0 } },
          ],
        })
      }
      return json(404, { error: { code: 'not_found', message: url } })
    }),
  )
}

afterEach(() => vi.unstubAllGlobals())

function Here() {
  return <p data-testid="here">{useLocation().search}</p>
}

function show(path: string) {
  return render(
    <MemoryRouter initialEntries={[path]}>
      <I18nProvider initial="en">
        <AuthProvider>
          <QueryProvider>
            <ToastProvider>
              <Routes>
                <Route path="/journeys" element={<><Journeys /><Here /></>} />
              </Routes>
            </ToastProvider>
          </QueryProvider>
        </AuthProvider>
      </I18nProvider>
    </MemoryRouter>,
  )
}

describe('the journeys page', () => {
  it('reads the first journey as a funnel, with the drop between steps', async () => {
    stub({ journeys: [buy], funnel })
    show('/journeys?range=6h')
    expect(await screen.findByRole('heading', { name: 'Buy' })).toBeInTheDocument()
    expect(await screen.findByText('400')).toBeInTheDocument()
    expect(screen.getByText('POST /checkout/{id}')).toBeInTheDocument()
    // The worst drop is the one the page points at.
    expect(screen.getByText('75% left here')).toBeInTheDocument()
    expect(calls.some((c) => c.url.includes('/journeys/1/funnel') && c.url.includes('from='))).toBe(true)
  })

  it('says when the spans name no user, rather than counting nobody', async () => {
    stub({ journeys: [buy], funnel: { ...funnel, identified: 0, steps: funnel.steps.map((s) => ({ ...s, users: 0, conversion: 0, overall: 0 })) } })
    show('/journeys')
    expect(await screen.findByText(/name no user/)).toBeInTheDocument()
  })

  it('defines a journey from the transactions the estate has', async () => {
    stub({ journeys: [] })
    show('/journeys')
    expect(await screen.findByText('No journeys yet')).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'New journey' }))
    await userEvent.type(screen.getByRole('textbox', { name: 'Name' }), 'Buy')
    await userEvent.click(screen.getByRole('combobox', { name: 'Step 1' }))
    await userEvent.click(await screen.findByRole('option', { name: 'web · GET /cart' }))
    await userEvent.click(screen.getByRole('combobox', { name: 'Step 2' }))
    await userEvent.click(await screen.findByRole('option', { name: 'api · POST /pay' }))
    await userEvent.click(screen.getByRole('button', { name: 'Save journey' }))

    await waitFor(() => expect(calls.some((c) => c.method === 'POST')).toBe(true))
    expect(calls.find((c) => c.method === 'POST')!.body).toEqual({
      name: 'Buy',
      window_minutes: 30,
      steps: [
        { service: 'web', transaction: 'GET /cart' },
        { service: 'api', transaction: 'POST /pay' },
      ],
    })
    await waitFor(() => expect(screen.getByTestId('here').textContent).toContain('journey=9'))
  })
})
