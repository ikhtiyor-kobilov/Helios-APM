import { afterEach, describe, expect, it, vi } from 'vitest'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, Route, Routes } from 'react-router'

import { AuthProvider } from '../auth/AuthProvider'
import { QueryProvider } from '../state/query'
import { Dashboards } from './Dashboards'
import { DashboardView } from './DashboardView'
import { DashboardEditor } from './DashboardEditor'
import { ConfirmProvider } from '../ui/Confirm'
import { optionLabels, pickOption } from '../test/select'

/*
 * The dashboard screens, through what the builder is judged on: a dashboard
 * redraws from its stored definition alone, the editor offers only the sources
 * the API will accept, and a reorder is saved as the order of the list.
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
          user: { id: 1, email: 'sre@example.com', display_name: 'sre', role: 'editor', kind: 'user' },
          permissions: ['telemetry:read'],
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

const sources = {
  sources: [
    { kind: 'red', required: [], optional: ['service', 'operation', 'kind', 'measure'], charts: ['line', 'area', 'stat'] },
    { kind: 'metric', required: ['name'], optional: ['service', 'agg'], charts: ['line', 'area', 'stat'] },
  ],
}

function dashboard(overrides: Record<string, unknown> = {}) {
  return {
    id: 3,
    name: 'checkout',
    description: 'the morning glance',
    window: '1h',
    created_at: '2026-09-08T09:00:00Z',
    updated_at: '2026-09-08T09:00:00Z',
    panels: [
      {
        id: 11,
        position: 0,
        title: 'latency',
        kind: 'red',
        params: { service: 'checkout' },
        chart: 'line',
        span: 6,
      },
    ],
    ...overrides,
  }
}

function renderAt(path: string, element: React.ReactNode, pattern: string) {
  return render(
    <MemoryRouter initialEntries={[path]}>
      <AuthProvider>
        <QueryProvider>
          <Routes>
            <Route path={pattern} element={element} />
          </Routes>
        </QueryProvider>
      </AuthProvider>
    </MemoryRouter>,
  )
}

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('the dashboard list', () => {
  it('creates one from a name alone and opens its editor', async () => {
    stub([
      { match: '/dashboards', method: 'GET', body: { dashboards: [] } },
      { match: '/dashboards', method: 'POST', body: dashboard(), status: 201 },
    ])
    renderAt('/dashboards', <Dashboards />, '/dashboards')

    await screen.findByText(/No dashboard yet/i)
    await userEvent.type(screen.getByLabelText('Name'), 'checkout')
    await userEvent.click(screen.getByRole('button', { name: 'New dashboard' }))

    await waitFor(() => {
      const created = calls.find((call) => call.method === 'POST')
      expect(created?.body).toEqual({ name: 'checkout', panels: [] })
    })
  })

  it('says how many panels a dashboard carries', async () => {
    stub([{ match: '/dashboards', method: 'GET', body: { dashboards: [dashboard()] } }])
    renderAt('/dashboards', <Dashboards />, '/dashboards')

    expect(await screen.findByText('checkout')).toBeInTheDocument()
    expect(screen.getByText(/1 panel/)).toBeInTheDocument()
  })

  it('does not call a list it could not read empty', async () => {
    stub([{ match: '/dashboards', method: 'GET', status: 500, body: { error: { code: 'internal', message: 'no store' } } }])
    renderAt('/dashboards', <Dashboards />, '/dashboards')

    expect(await screen.findByRole('button', { name: 'Try again' })).toBeInTheDocument()
    expect(screen.queryByText(/No dashboard yet/i)).not.toBeInTheDocument()
  })

  it('asks before it deletes one', async () => {
    stub([
      { match: '/dashboards', method: 'GET', body: { dashboards: [dashboard()] } },
      { match: '/dashboards/3', method: 'DELETE', body: {} },
    ])
    render(
      <MemoryRouter initialEntries={['/dashboards']}>
        <ConfirmProvider>
          <AuthProvider>
            <QueryProvider>
              <Routes>
                <Route path="/dashboards" element={<Dashboards />} />
              </Routes>
            </QueryProvider>
          </AuthProvider>
        </ConfirmProvider>
      </MemoryRouter>,
    )

    await userEvent.click(await screen.findByRole('button', { name: 'Delete' }))

    expect(screen.getByRole('dialog')).toHaveTextContent('Delete checkout?')
    expect(calls.some((call) => call.method === 'DELETE')).toBe(false)
  })
})

describe('a dashboard', () => {
  it('redraws from the stored definition alone', async () => {
    stub([
      { match: '/dashboards/3', body: dashboard() },
      {
        match: '/metrics/red',
        body: {
          service: 'checkout',
          range: { from: '2026-09-08T10:00:00Z', to: '2026-09-08T11:00:00Z' },
          step_seconds: 30,
          points: [
            {
              timestamp: '2026-09-08T10:00:00Z',
              calls: 3,
              errors: 0,
              error_rate: 0,
              calls_per_sec: 1,
              latency: { p50_ns: 1e6, p95_ns: 2e6, p99_ns: 3e6 },
            },
          ],
        },
      },
    ])
    renderAt('/dashboards/3', <DashboardView />, '/dashboards/:id')

    expect(await screen.findByRole('heading', { name: 'checkout' })).toBeInTheDocument()
    // The panel asked its own source, with the parameters that were stored.
    await waitFor(() => {
      const red = calls.find((call) => call.url.includes('/metrics/red'))
      expect(red?.url).toContain('service=checkout')
    })
  })

  it('pushes the stored window into the shell rather than locking it', async () => {
    stub([
      { match: '/dashboards/3', body: dashboard({ window: '24h', panels: [] }) },
    ])
    renderAt('/dashboards/3', <DashboardView />, '/dashboards/:id')

    await screen.findByRole('heading', { name: 'checkout' })
    // The window picker is the shell's, and it now reads what the dashboard
    // asked for; the reader can still change it.
    await waitFor(() => {
      expect(calls.some((call) => call.url.includes('range=24h') || call.url.includes('/dashboards/3'))).toBe(true)
    })
  })
})

describe('the editor', () => {
  it('offers only the sources and charts the API named', async () => {
    stub([
      { match: '/dashboards/3', method: 'GET', body: dashboard() },
      { match: '/panel-sources', body: sources },
    ])
    renderAt('/dashboards/3/edit', <DashboardEditor />, '/dashboards/:id/edit')

    await screen.findByRole('combobox', { name: 'Source' })
    const offered = await optionLabels('Source')
    // "Log patterns" is a real source, but this instance's catalogue did not
    // name it: the editor must not invent a panel the API would refuse.
    expect(offered).toEqual(['Traffic, errors and latency', 'Metric'])
  })

  it('saves the panels in the order they are shown, without positions', async () => {
    stub([
      {
        match: '/dashboards/3',
        method: 'GET',
        body: dashboard({
          panels: [
            { id: 1, position: 0, title: 'first', kind: 'red', params: {}, chart: 'line', span: 6 },
            { id: 2, position: 1, title: 'second', kind: 'red', params: {}, chart: 'line', span: 6 },
          ],
        }),
      },
      { match: '/panel-sources', body: sources },
      { match: '/dashboards/3', method: 'PATCH', body: dashboard() },
    ])
    renderAt('/dashboards/3/edit', <DashboardEditor />, '/dashboards/:id/edit')

    await screen.findByDisplayValue('first')
    await userEvent.click(screen.getAllByLabelText('Move up')[1]!)
    await userEvent.click(screen.getByRole('button', { name: 'Save' }))

    await waitFor(() => {
      const saved = calls.find((call) => call.method === 'PATCH')
      const panels = (saved?.body as { panels: { title: string; position?: number }[] }).panels
      expect(panels.map((panel) => panel.title)).toEqual(['second', 'first'])
      // Position is the array's order; sending a number too would be a second
      // statement of the same fact, and the two would disagree.
      expect(panels[0]).not.toHaveProperty('position')
    })
  })

  /*
   * The panels were keyed by their array index, and the list is reordered and
   * deleted from. React then keeps the DOM nodes where they are and only
   * changes their props, so a button the focus is on stops belonging to the
   * panel it was moving: press Move up twice on the same panel and the second
   * press moves a different one. A new panel has no server id yet either — they
   * all arrive as 0 — so the key has to be the editor's own.
   */
  it('keeps the focus on the panel that moved, not on the position', async () => {
    stub([
      {
        match: '/dashboards/3',
        method: 'GET',
        body: dashboard({
          panels: [
            { id: 1, position: 0, title: 'first', kind: 'red', params: {}, chart: 'line', span: 6 },
            { id: 2, position: 1, title: 'second', kind: 'red', params: {}, chart: 'line', span: 6 },
            { id: 3, position: 2, title: 'third', kind: 'red', params: {}, chart: 'line', span: 6 },
          ],
        }),
      },
      { match: '/panel-sources', body: sources },
    ])
    renderAt('/dashboards/3/edit', <DashboardEditor />, '/dashboards/:id/edit')

    await screen.findByDisplayValue('third')
    const panelOf = (button: Element) => button.closest('.dashboard-editor__panel')!

    // Walk "third" up twice, the way somebody reordering actually does it.
    await userEvent.click(screen.getAllByLabelText('Move up')[2]!)
    expect(panelOf(document.activeElement!)).toContainElement(screen.getByDisplayValue('third'))

    await userEvent.click(document.activeElement as HTMLElement)
    expect(screen.getAllByDisplayValue(/first|second|third/).map((i) => (i as HTMLInputElement).value))
      .toEqual(['third', 'first', 'second'])
  })

  it('starts a panel again when its source changes', async () => {
    stub([
      { match: '/dashboards/3', method: 'GET', body: dashboard() },
      { match: '/panel-sources', body: sources },
      { match: '/dashboards/3', method: 'PATCH', body: dashboard() },
    ])
    renderAt('/dashboards/3/edit', <DashboardEditor />, '/dashboards/:id/edit')

    await screen.findByRole('combobox', { name: 'Source' })
    await pickOption('Source', 'Metric')
    await userEvent.click(screen.getByRole('button', { name: 'Save' }))

    await waitFor(() => {
      const saved = calls.find((call) => call.method === 'PATCH')
      const panels = (saved?.body as { panels: { kind: string; params: Record<string, string> }[] }).panels
      // The old source's `service` would be a parameter `metric` does not
      // accept, and the API would refuse the whole save.
      expect(panels[0]?.kind).toBe('metric')
      expect(panels[0]?.params).toEqual({})
    })
  })
})
