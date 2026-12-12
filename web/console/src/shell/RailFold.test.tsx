import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter } from 'react-router'

import { Sidebar } from './Sidebar'
import { AuthProvider } from '../auth/AuthProvider'
import { I18nProvider } from '../i18n/I18nProvider'
import { QueryProvider } from '../state/query'
import type { Incident } from '../lib/api'

/*
 * The rail folds to its icons and remembers it. Folded, every link keeps its
 * name — it is the label that leaves the screen, not the link's accessible
 * name — and `[` folds it from the keyboard except while somebody is typing.
 */

beforeEach(() => {
  window.localStorage.clear()
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      const body = url.includes('/auth/me')
        ? {
            user: { id: 1, email: 'sre@example.com', display_name: 'sre', role: 'admin', kind: 'user' },
            permissions: ['telemetry:read', 'incidents:read'],
            scope: { mode: 'all', services: [] },
            auth_enabled: true,
          }
        : {}
      return { ok: true, status: 200, statusText: '200', json: async () => body }
    }) as unknown as typeof fetch,
  )
})

afterEach(() => vi.unstubAllGlobals())

function show(incidents: Incident[] | null = null) {
  return render(
    <MemoryRouter>
      <I18nProvider initial="en">
        <AuthProvider>
          <QueryProvider>
            <Sidebar incidents={incidents} />
            <input aria-label="somewhere to type" />
          </QueryProvider>
        </AuthProvider>
      </I18nProvider>
    </MemoryRouter>,
  )
}

describe('the rail', () => {
  it('folds and unfolds, keeps the link names, and remembers', async () => {
    show()
    const toggle = await screen.findByRole('button', { name: 'Fold the rail' })
    await userEvent.click(toggle)

    expect(screen.getByRole('navigation')).toHaveClass('is-collapsed')
    expect(screen.getByRole('link', { name: 'Traces' })).toBeInTheDocument()
    expect(document.documentElement.dataset.rail).toBe('collapsed')
    expect(window.localStorage.getItem('helios.rail')).toBe('collapsed')

    await userEvent.click(screen.getByRole('button', { name: 'Unfold the rail' }))
    expect(screen.getByRole('navigation')).not.toHaveClass('is-collapsed')
  })

  it('folds on [ but not while typing', async () => {
    show()
    await screen.findByRole('button', { name: 'Fold the rail' })

    fireEvent.keyDown(screen.getByLabelText('somewhere to type'), { key: '[' })
    expect(screen.getByRole('navigation')).not.toHaveClass('is-collapsed')

    fireEvent.keyDown(window, { key: '[' })
    await waitFor(() => expect(screen.getByRole('navigation')).toHaveClass('is-collapsed'))
  })

  // Folded, the label leaves the screen; the tooltip brings it back for the
  // pointer and the keyboard alike, with the page's g-shortcut beside it.
  it('names a folded link on focus, with its shortcut', async () => {
    show()
    await userEvent.click(await screen.findByRole('button', { name: 'Fold the rail' }))
    act(() => screen.getByRole('link', { name: 'Traces' }).focus())
    const tip = document.body.querySelector('.rail-tip')
    expect(tip).toHaveTextContent('Traces')
    expect(tip?.querySelector('.rail-tip-keys')).toHaveTextContent('gt')
    act(() => screen.getByRole('link', { name: 'Traces' }).blur())
    expect(document.body.querySelector('.rail-tip')).toBeNull()
  })

  it('counts the open incidents beside their link, in words for a reader', async () => {
    show([{ id: 1, service: 'a', status: 'open' }, { id: 2, service: 'b', status: 'acknowledged' }] as unknown as Incident[])
    const link = await screen.findByRole('link', { name: /^Incidents\W+2 open$/ })
    expect(link.querySelector('.nav-badge')).toHaveTextContent('2')
  })
})

describe('the rail’s groups', () => {
  it('fold under their heading and stay folded', async () => {
    show()
    const heading = await screen.findByRole('button', { name: 'Investigate' })
    expect(heading).toHaveAttribute('aria-expanded', 'true')
    await userEvent.click(heading)
    expect(heading).toHaveAttribute('aria-expanded', 'false')
    expect(screen.queryByRole('link', { name: 'Traces' })).toBeNull()
    expect(JSON.parse(window.localStorage.getItem('helios.rail.folded') ?? '[]')).toEqual(['nav.group.investigate'])
  })
})
