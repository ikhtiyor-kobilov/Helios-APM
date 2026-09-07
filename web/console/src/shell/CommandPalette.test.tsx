import { afterEach, describe, expect, it, vi } from 'vitest'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, Route, Routes } from 'react-router'

import { AuthProvider } from '../auth/AuthProvider'
import { I18nProvider } from '../i18n/I18nProvider'
import { QueryProvider } from '../state/query'
import { CommandPalette } from './CommandPalette'

/*
 * The palette, through what it is for: reaching a page or a service in three
 * keystrokes, and never doing anything with consequences.
 */

function jsonResponse(status: number, body: unknown): Response {
  return { ok: status < 400, status, statusText: String(status), json: async () => body } as Response
}

function stub() {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      if (url.includes('/auth/me')) {
        return jsonResponse(200, {
          user: { id: 1, email: 'sre@example.com', display_name: 'sre', role: 'admin', kind: 'user' },
          permissions: ['telemetry:read', 'incidents:read', 'alerts:read', 'slo:read', 'users:read'],
          scope: { mode: 'all', services: [] },
          auth_enabled: true,
        })
      }
      if (url.includes('/services')) {
        return jsonResponse(200, {
          range: { from: '2026-09-06T10:00:00Z', to: '2026-09-06T11:00:00Z' },
          services: [
            { name: 'checkout', calls: 10, errors: 0, error_rate: 0, calls_per_sec: 1, latency: { p50_ns: 1, p95_ns: 2, p99_ns: 3 }, environments: [], versions: [], last_seen: '2026-09-06T11:00:00Z' },
            { name: 'payments', calls: 10, errors: 0, error_rate: 0, calls_per_sec: 1, latency: { p50_ns: 1, p95_ns: 2, p99_ns: 3 }, environments: [], versions: [], last_seen: '2026-09-06T11:00:00Z' },
          ],
        })
      }
      if (url.includes('/health')) {
        return jsonResponse(200, { status: 'ok', version: 'test', pillars: { logs: true, metrics: true, profiles: true } })
      }
      return jsonResponse(200, {})
    }),
  )
}

afterEach(() => vi.unstubAllGlobals())

function renderPalette() {
  stub()
  return render(
    <MemoryRouter initialEntries={['/?range=1h']}>
      <I18nProvider initial="en">
        <AuthProvider>
          <QueryProvider>
            <CommandPalette />
            <Routes>
              <Route path="/" element={<p>services page</p>} />
              <Route path="/services/:name" element={<p>service page</p>} />
              <Route path="/glossary" element={<p>glossary page</p>} />
            </Routes>
          </QueryProvider>
        </AuthProvider>
      </I18nProvider>
    </MemoryRouter>,
  )
}

describe('CommandPalette', () => {
  it('opens on ctrl-K and closes on Escape', async () => {
    renderPalette()
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()

    await userEvent.keyboard('{Control>}k{/Control}')
    expect(await screen.findByRole('dialog')).toBeInTheDocument()

    await userEvent.keyboard('{Escape}')
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })

  it('reaches a service by typing part of its name', async () => {
    renderPalette()
    await userEvent.keyboard('{Control>}k{/Control}')
    await screen.findByRole('dialog')
    // The service list has to have arrived before it can be searched.
    await screen.findByRole('option', { name: 'checkout' })

    await userEvent.type(screen.getByRole('textbox'), 'check')
    await userEvent.keyboard('{Enter}')

    expect(await screen.findByText('service page')).toBeInTheDocument()
  })

  it('says so rather than listing everything when nothing matches', async () => {
    renderPalette()
    await userEvent.keyboard('{Control>}k{/Control}')
    await userEvent.type(await screen.findByRole('textbox'), 'zzzzz')
    expect(screen.getByText('Nothing matches that')).toBeInTheDocument()
  })

  it('offers language switching and nothing with consequences', async () => {
    renderPalette()
    await userEvent.keyboard('{Control>}k{/Control}')
    await screen.findByRole('dialog')

    expect(screen.getByRole('option', { name: /Language: Русский/ })).toBeInTheDocument()
    // Nothing that silences, deletes or deploys belongs behind a fuzzy match.
    for (const forbidden of [/silence/i, /delete/i, /acknowledge/i, /resolve/i]) {
      expect(screen.queryByRole('option', { name: forbidden })).not.toBeInTheDocument()
    }
  })
})
