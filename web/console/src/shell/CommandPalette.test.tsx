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
              <Route path="/services" element={<p>services list</p>} />
              <Route path="/applications" element={<p>applications page</p>} />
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

    await userEvent.type(screen.getByRole('combobox'), 'check')
    await userEvent.keyboard('{Enter}')

    expect(await screen.findByText('service page')).toBeInTheDocument()
  })

  it('goes to the services list where it now lives, and offers no estate-wide map', async () => {
    renderPalette()
    await userEvent.keyboard('{Control>}k{/Control}')
    await screen.findByRole('dialog')
    expect(screen.queryByRole('option', { name: 'Service map' })).not.toBeInTheDocument()

    await userEvent.type(screen.getByRole('combobox'), 'Services')
    await userEvent.keyboard('{Enter}')
    expect(await screen.findByText('services list')).toBeInTheDocument()
  })

  it('says so rather than listing everything when nothing matches', async () => {
    renderPalette()
    await userEvent.keyboard('{Control>}k{/Control}')
    await userEvent.type(await screen.findByRole('combobox'), 'zzzzz')
    expect(screen.getByText('Nothing matches that')).toBeInTheDocument()
  })

  /*
   * Escape was handled on the input's own onKeyDown, which is fine right up
   * until the focus is anywhere else in the dialog — on an option reached by
   * Tab, say — and then the only way out of a modal covering the page was the
   * mouse.
   */
  it('closes on Escape from anywhere inside it, not only from the box', async () => {
    renderPalette()
    await userEvent.keyboard('{Control>}k{/Control}')
    await screen.findByRole('dialog')

    const option = await screen.findByRole('option', { name: 'checkout' })
    option.focus()

    await userEvent.keyboard('{Escape}')
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })

  it('gives the focus back to whatever had it', async () => {
    renderPalette()
    const before = await screen.findByText('services page')
    before.setAttribute('tabindex', '-1')
    before.focus()

    await userEvent.keyboard('{Control>}k{/Control}')
    await screen.findByRole('dialog')
    expect(document.activeElement).toBe(screen.getByRole('combobox'))

    await userEvent.keyboard('{Escape}')
    expect(document.activeElement).toBe(before)
  })

  /*
   * The focus never leaves the box while the arrows move down the list, so
   * without aria-activedescendant a reader is told nothing at all about what
   * Enter is about to do. The rows also hung off the listbox through two
   * unroled elements, which is not a listbox as far as ARIA is concerned.
   */
  it('names the highlighted row, and owns its rows properly', async () => {
    renderPalette()
    await userEvent.keyboard('{Control>}k{/Control}')
    const box = await screen.findByRole('combobox')
    await screen.findByRole('option', { name: 'checkout' })

    const first = screen.getAllByRole('option')[0]!
    expect(box).toHaveAttribute('aria-activedescendant', first.id)

    await userEvent.keyboard('{ArrowDown}')
    const second = screen.getAllByRole('option')[1]!
    expect(box).toHaveAttribute('aria-activedescendant', second.id)

    // Sections are groups inside the listbox rather than anonymous list items.
    expect(screen.getByRole('group', { name: 'Pages' })).toBeInTheDocument()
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
