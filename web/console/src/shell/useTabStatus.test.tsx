import { afterEach, expect, it, vi } from 'vitest'
import { renderHook, waitFor } from '@testing-library/react'

import type { ReactNode } from 'react'

import { MemoryRouter } from 'react-router'

import { AuthProvider } from '../auth/AuthProvider'
import { I18nProvider } from '../i18n/I18nProvider'
import { setOptedIn } from './desktopNotify'
import { useTabStatus } from './useTabStatus'

/*
 * A console left in a background tab still has to say something is wrong:
 * the count of unresolved incidents in the title and a red dot on the icon.
 */

let asked: string[]

function respond(permissions: string[], incidents: unknown[] | (() => unknown[])) {
  asked = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      asked.push(url)
      const body = url.includes('/auth/me')
        ? { user: { id: 1, email: 'sre@example.com', role: 'viewer', kind: 'user' }, permissions, scope: { mode: 'all', services: [] }, auth_enabled: true }
        : { incidents: typeof incidents === 'function' ? incidents() : incidents }
      return { ok: true, status: 200, statusText: '200', json: async () => body }
    }),
  )
}

const wrapper = ({ children }: { children: ReactNode }) => (
  <MemoryRouter>
    <I18nProvider initial="en">
      <AuthProvider>{children}</AuthProvider>
    </I18nProvider>
  </MemoryRouter>
)

const alertIcon = () => document.head.querySelector('link[rel="icon"][href="/favicon-alert.svg"]')

afterEach(() => {
  vi.unstubAllGlobals()
  document.title = 'SIRIUS'
})

it('puts the unresolved incidents on the tab, and takes them off again', async () => {
  respond(['incidents:read'], [{ id: 1 }, { id: 2 }])
  const { unmount } = renderHook(() => useTabStatus(), { wrapper })

  await waitFor(() => expect(document.title).toBe('(2) SIRIUS'))
  expect(alertIcon()).not.toBeNull()

  unmount()
  expect(document.title).toBe('SIRIUS')
  expect(alertIcon()).toBeNull()
})

it('does not ask for incidents a reader may not see', async () => {
  respond([], [{ id: 1 }])
  renderHook(() => useTabStatus(), { wrapper })
  await waitFor(() => expect(asked.some((url) => url.includes('/auth/me'))).toBe(true))
  await new Promise((resolve) => setTimeout(resolve, 20))
  expect(asked.some((url) => url.includes('/incidents'))).toBe(false)
  expect(document.title).toBe('SIRIUS')
  expect(alertIcon()).toBeNull()
})

it('pops up a desktop notification for an incident that opens while watching, not for those already open', async () => {
  const shown: { title: string; body?: string; tag?: string }[] = []
  class FakeNotification {
    static permission = 'granted'
    onclick: (() => void) | null = null
    constructor(title: string, options: NotificationOptions) {
      shown.push({ title, body: options.body, tag: options.tag })
    }
    close() {}
  }
  vi.stubGlobal('Notification', FakeNotification)
  vi.stubGlobal('isSecureContext', true)
  setOptedIn(true)
  let open = [{ id: 1, title: 'old', severity: 'warning', status: 'open' }]
  respond(['incidents:read'], () => open)
  renderHook(() => useTabStatus(40), { wrapper })
  await waitFor(() => expect(document.title).toBe('(1) SIRIUS'))
  open = [...open, { id: 2, title: 'Error rate on orders', severity: 'critical', status: 'open', service: 'orders' } as never]
  await waitFor(() => expect(shown).toHaveLength(1))
  expect(shown[0]).toEqual({ title: 'SIRIUS: new critical incident', body: 'Error rate on orders — orders', tag: 'sirius-incident-2' })
  window.localStorage.clear()
})
