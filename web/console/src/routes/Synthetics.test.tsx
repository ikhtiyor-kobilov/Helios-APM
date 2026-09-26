import { afterEach, describe, expect, it, vi } from 'vitest'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'

import { AuthProvider } from '../auth/AuthProvider'
import { I18nProvider } from '../i18n/I18nProvider'
import { QueryProvider } from '../state/query'
import { Synthetics } from './Synthetics'

function jsonResponse(status: number, body: unknown): Response {
  return { ok: status < 400, status, statusText: String(status), json: async () => body } as Response
}

let calls: { url: string; method: string; body?: string }[]

function stub(permissions: string[], checks: unknown[]) {
  calls = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      calls.push({ url, method: init?.method ?? 'GET', body: init?.body as string | undefined })
      if (url.includes('/auth/me')) {
        return jsonResponse(200, {
          user: { id: 1, email: 'a@example.com', display_name: 'a', role: 'admin', kind: 'user' },
          permissions,
          scope: { mode: 'all', services: [] },
          auth_enabled: true,
        })
      }
      if (url.includes('/synthetics/1/run'))
        return jsonResponse(200, { at: new Date().toISOString(), duration_ms: 42, ok: true })
      if (url.endsWith('/synthetics') && init?.method === 'POST') return jsonResponse(201, {})
      if (url.includes('/synthetics')) return jsonResponse(200, { checks })
      return jsonResponse(404, { error: { code: 'not_found', message: url } })
    }),
  )
}

function renderPage() {
  return render(
    <MemoryRouter>
      <I18nProvider initial="en">
        <AuthProvider>
          <QueryProvider>
            <Synthetics />
          </QueryProvider>
        </AuthProvider>
      </I18nProvider>
    </MemoryRouter>,
  )
}

const DOWN = {
  id: 1,
  name: 'shop up',
  url: 'https://shop.example.com/health',
  method: 'GET',
  interval_seconds: 60,
  timeout_ms: 10000,
  service: 'checkout',
  enabled: true,
  last: { at: new Date().toISOString(), duration_ms: 120, status: 503, ok: false, error: 'got 503' },
}

describe('Synthetics', () => {
  afterEach(() => vi.unstubAllGlobals())

  it('says a failing check is down and why', async () => {
    stub(['telemetry:read'], [DOWN])
    renderPage()

    expect(await screen.findByText('shop up')).toBeInTheDocument()
    expect(screen.getByText('Down')).toBeInTheDocument()
    expect(screen.getByText('got 503')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'checkout' })).toHaveAttribute('href', '/services/checkout')
  })

  it('offers no form and no buttons to a reader who cannot change settings', async () => {
    stub(['telemetry:read'], [DOWN])
    renderPage()
    await screen.findByText('shop up')

    expect(screen.queryByRole('button', { name: /Run shop up now/ })).toBeNull()
    expect(screen.queryByText('Add a check')).toBeNull()
  })

  it('lets an administrator run a check and add one', async () => {
    stub(['telemetry:read', 'settings:write'], [DOWN])
    renderPage()

    await userEvent.click(await screen.findByRole('button', { name: 'Run shop up now' }))
    await waitFor(() =>
      expect(calls.some((c) => c.url.includes('/synthetics/1/run') && c.method === 'POST')).toBe(true),
    )

    await userEvent.type(screen.getByLabelText('Name'), 'api health')
    await userEvent.type(screen.getByLabelText('URL'), 'https://api.example.com/healthz')
    await userEvent.click(screen.getByRole('button', { name: 'Add check' }))

    await waitFor(() => {
      const created = calls.find((c) => c.url.endsWith('/synthetics') && c.method === 'POST')
      expect(created?.body).toContain('https://api.example.com/healthz')
    })
  })
})
