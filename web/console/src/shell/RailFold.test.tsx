import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter } from 'react-router'

import { Sidebar } from './Sidebar'
import { AuthProvider } from '../auth/AuthProvider'
import { I18nProvider } from '../i18n/I18nProvider'
import { QueryProvider } from '../state/query'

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
            permissions: ['telemetry:read'],
            scope: { mode: 'all', services: [] },
            auth_enabled: true,
          }
        : {}
      return { ok: true, status: 200, statusText: '200', json: async () => body }
    }) as unknown as typeof fetch,
  )
})

afterEach(() => vi.unstubAllGlobals())

function show() {
  return render(
    <MemoryRouter initialEntries={['/traces']}>
      <I18nProvider initial="en">
        <AuthProvider>
          <QueryProvider>
            <Sidebar />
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
})
