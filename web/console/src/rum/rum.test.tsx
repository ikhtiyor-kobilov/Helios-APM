import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter, Route, Routes } from 'react-router'
import type { ReactNode } from 'react'

import { AuthProvider } from '../auth/AuthProvider'
import { I18nProvider } from '../i18n/I18nProvider'
import { QueryProvider } from '../state/query'
import { ConfirmProvider } from '../ui/Confirm'
import { ToastProvider } from '../ui/Toast'
import { Experience } from './Experience'
import { ExperienceApp } from './ExperienceApp'
import { RumApps, webSnippet } from '../routes/admin/RumApps'

/*
 * The Experience pages and the RUM app setup, clicked through: the list of
 * apps, one app's errors and sessions opened down to the trace, and an app
 * created with the tag a site pastes.
 */

let calls: { url: string; method: string; body: unknown }[] = []

function stub(handlers: Record<string, unknown>, permissions = ['settings:read', 'settings:write', 'telemetry:read']) {
  calls = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      const method = init?.method ?? 'GET'
      calls.push({ url, method, body: init?.body ? JSON.parse(String(init.body)) : undefined })
      const json = (status: number, body: unknown) =>
        ({ ok: status < 400, status, statusText: String(status), json: async () => body }) as Response
      if (url.includes('/auth/me')) {
        return json(200, {
          user: { id: 1, email: 'admin@example.com', display_name: 'admin', role: 'admin', kind: 'user' },
          permissions,
          scope: { mode: 'all', services: [] },
          auth_enabled: true,
        })
      }
      // Longest match first, so /rum/errors/42 is not answered as /rum/errors.
      const key = Object.keys(handlers)
        .sort((a, b) => b.length - a.length)
        .find((k) => {
          const [m, path] = k.includes(' ') ? k.split(' ') : ['GET', k]
          return m === method && url.includes(path!)
        })
      return key ? json(200, handlers[key]) : json(404, { error: { code: 'not_found', message: url } })
    }) as unknown as typeof fetch,
  )
}

afterEach(() => vi.unstubAllGlobals())

function show(path: string, page: ReactNode, route = '*') {
  return render(
    <MemoryRouter initialEntries={[path]}>
      <I18nProvider initial="en">
        <ToastProvider>
          <ConfirmProvider>
            <AuthProvider>
              <QueryProvider>
                <Routes>
                  <Route path={route} element={page} />
                </Routes>
              </QueryProvider>
            </AuthProvider>
          </ConfirmProvider>
        </ToastProvider>
      </I18nProvider>
    </MemoryRouter>,
  )
}

const summary = {
  app: 'shop-web', platform: 'web', sessions: 120, page_views: 480, errors: 9, error_sessions: 6, crashes: 0, anrs: 0,
  load_p75_ms: 1830, lcp_p75_ms: 4600, inp_p75_ms: 180, cls_p75: 0.05, fcp_p75_ms: 1200, ttfb_p75_ms: 300,
  requests: 900, failed_requests: 18, last_seen: '2026-12-01T12:00:00Z',
}

describe('Experience', () => {
  it('lists apps with their vitals rated by Google’s thresholds', async () => {
    stub({ '/rum/summary': { apps: [{ ...summary, id: 1, enabled: true }] } })
    show('/experience?range=1h', <Experience />)
    const link = await screen.findByRole('link', { name: 'shop-web' })
    expect(link).toHaveAttribute('href', '/experience/shop-web?range=1h')
    // LCP 4.6 s is poor (> 4 s); INP 180 ms is good.
    expect(screen.getByTitle('Poor')).toHaveTextContent('4.6 s')
    expect(screen.getAllByTitle('Good').some((n) => n.textContent === '180 ms')).toBe(true)
    // 6 of 120 sessions met an error.
    expect(screen.getAllByText(/^5(.0)?%$/).length).toBeGreaterThan(0)
  })

  it('sends an administrator with no app to the setup', async () => {
    stub({ '/rum/summary': { apps: [] } })
    show('/experience', <Experience />)
    expect(await screen.findByRole('link', { name: 'Set up a RUM app' })).toHaveAttribute('href', '/admin/rum')
  })
})

describe('one app', () => {
  const handlers = {
    '/rum/overview': {
      summary, step: '1m', series: [],
      ratings: [{ metric: 'lcp', good: 30, needs_improvement: 20, poor: 50 }],
    },
    '/rum/errors?': {
      errors: [{
        fingerprint: '42', event: 'exception', type: 'TypeError', message: "Cannot read properties of undefined (reading 'id')",
        source: 'https://shop.example.com/assets/index-D7zvQ9LB.js:1', count: 9, sessions: 6,
        first_seen: '2026-12-01T10:00:00Z', last_seen: '2026-12-01T11:59:00Z', pages: ['/orders/{id}'], versions: ['2.4.1'],
      }],
    },
    '/rum/errors/42': {
      group: { fingerprint: '42', event: 'exception', type: 'TypeError', message: "Cannot read properties of undefined (reading 'id')",
        source: 'https://shop.example.com/assets/index-D7zvQ9LB.js:1', count: 9, sessions: 6,
        first_seen: '2026-12-01T10:00:00Z', last_seen: '2026-12-01T11:59:00Z', pages: [], versions: [] },
      stack: 'TypeError: Cannot read properties of undefined\n    at render (index-D7zvQ9LB.js:1:2345)',
      browsers: [{ value: 'Chrome 131', count: 9 }], oses: [], versions: [], pages: [],
      occurrences: [{ at: '2026-12-01T11:59:00Z', session_id: 'abcdef0123456789', page: '/orders/1842', browser: 'Chrome 131',
        os: 'Windows 10.0', app_version: '2.4.1', device: 'desktop', trace_id: '0af7651916cd43dd8448eb211c80319c', message: '' }],
    },
    '/rum/sessions?': {
      sessions: [{ id: 'abcdef0123456789', start: '2026-12-01T11:58:00Z', end: '2026-12-01T11:59:30Z', views: 2, errors: 1,
        browser: 'Chrome 131', os: 'Windows 10.0', device: 'desktop', app_version: '2.4.1', entry_page: '/', last_page: '/orders/{id}' }],
    },
    '/rum/sessions/abcdef0123456789': {
      session: { id: 'abcdef0123456789', start: '2026-12-01T11:58:00Z', end: '2026-12-01T11:59:30Z', views: 2, errors: 1,
        browser: 'Chrome 131', os: 'Windows 10.0', device: 'desktop', app_version: '2.4.1', entry_page: '/', last_page: '/orders/{id}' },
      truncated: false,
      timeline: [
        { at: '2026-12-01T11:58:00Z', kind: 'event', name: 'browser.page_view', page: '/' },
        { at: '2026-12-01T11:59:00Z', kind: 'span', name: 'POST', detail: 'POST https://api.shop.example/orders', duration_ms: 812,
          status: 502, failed: true, trace_id: '1111651916cd43dd8448eb211c80319c' },
      ],
    },
  }

  it('opens an error to its stack and the trace of an occurrence', async () => {
    stub(handlers)
    const user = userEvent.setup()
    show('/experience/shop-web?range=1h', <ExperienceApp />, '/experience/:app')
    expect(await screen.findByText('Core Web Vitals')).toBeInTheDocument()

    await user.click(screen.getByRole('tab', { name: /Script errors/ }))
    await user.click(await screen.findByText('TypeError'))
    // The message as the browser recorded it, then the stack.
    expect(await screen.findByText(/at render \(index-D7zvQ9LB\.js:1:2345\)/)).toBeInTheDocument()
    const trace = screen.getByRole('link', { name: /^0af76519/ })
    expect(trace).toHaveAttribute('href', '/traces/0af7651916cd43dd8448eb211c80319c')
  })

  it('opens a session to its timeline, failed request first-class', async () => {
    stub(handlers)
    const user = userEvent.setup()
    show('/experience/shop-web?range=1h&tab=sessions', <ExperienceApp />, '/experience/:app')
    const cell = await screen.findByText('/orders/{id}')
    await user.click(cell)
    const timeline = await screen.findByRole('list')
    expect(within(timeline).getByText(/POST https:\/\/api\.shop\.example\/orders/)).toBeInTheDocument()
    expect(within(timeline).getByRole('link', { name: 'Open trace' })).toHaveAttribute(
      'href',
      '/traces/1111651916cd43dd8448eb211c80319c',
    )
  })
})

describe('RUM apps', () => {
  it('creates a web app and shows the tag to paste', async () => {
    const created = {
      id: 7, name: 'shop-web', platform: 'web', public_key: 'hrum_AAAAAAAAAAAAAAAAAAAAAAAA',
      allowed_origins: ['https://shop.example.com'], sample_rate: 0.5, enabled: true, console: false,
      created_at: '2026-12-01T12:00:00Z', created_by: 'admin@example.com',
    }
    let listed: unknown[] = []
    stub({ '/rum/apps': { apps: listed }, 'POST /rum/apps': created })
    const user = userEvent.setup()
    show('/admin/rum', <RumApps />)
    await screen.findByText('No RUM app yet')

    await user.type(screen.getByLabelText('Application name'), 'shop-web')
    await user.type(screen.getByLabelText('Allowed origins'), 'https://shop.example.com')
    const rate = screen.getByLabelText('Sessions reported, %')
    await user.clear(rate)
    await user.type(rate, '50')
    listed = [created]
    stub({ '/rum/apps': { apps: listed }, 'POST /rum/apps': created })
    await user.click(screen.getByRole('button', { name: 'Add RUM app' }))

    await waitFor(() => expect(calls.some((c) => c.method === 'POST')).toBe(true))
    const post = calls.find((c) => c.method === 'POST')
    expect(post?.body).toEqual({
      name: 'shop-web', platform: 'web', allowed_origins: ['https://shop.example.com'], sample_rate: 0.5, console: false,
    })
    // The setup opens on the new app.
    expect(await screen.findByText(/data-key="hrum_AAAAAAAAAAAAAAAAAAAAAAAA"/)).toBeInTheDocument()
  })

  it('writes the script tag with the sample rate only when it is below one', () => {
    expect(webSnippet('https://apm.example.com', 'hrum_X', 1)).not.toContain('data-sample-rate')
    expect(webSnippet('https://apm.example.com', 'hrum_X', 0.25)).toContain('data-sample-rate="0.25"')
    expect(webSnippet('https://apm.example.com', 'hrum_X', 1)).toContain('src="https://apm.example.com/rum/helios-rum.js"')
  })
})
