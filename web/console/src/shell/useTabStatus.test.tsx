import { afterEach, expect, it, vi } from 'vitest'
import { renderHook, waitFor } from '@testing-library/react'

import type { ReactNode } from 'react'

import { AuthProvider } from '../auth/AuthProvider'
import { useTabStatus } from './useTabStatus'

/*
 * A console left in a background tab still has to say something is wrong:
 * the count of unresolved incidents in the title and a red dot on the icon.
 */

let asked: string[]

function respond(permissions: string[], incidents: unknown[]) {
  asked = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      asked.push(url)
      const body = url.includes('/auth/me')
        ? { user: { id: 1, email: 'sre@example.com', role: 'viewer', kind: 'user' }, permissions, scope: { mode: 'all', services: [] }, auth_enabled: true }
        : { incidents }
      return { ok: true, status: 200, statusText: '200', json: async () => body }
    }),
  )
}

const wrapper = ({ children }: { children: ReactNode }) => <AuthProvider>{children}</AuthProvider>

const alertIcon = () => document.head.querySelector('link[rel="icon"][href="/favicon-alert.svg"]')

afterEach(() => {
  vi.unstubAllGlobals()
  document.title = 'HELIOS'
})

it('puts the unresolved incidents on the tab, and takes them off again', async () => {
  respond(['incidents:read'], [{ id: 1 }, { id: 2 }])
  const { unmount } = renderHook(() => useTabStatus(), { wrapper })

  await waitFor(() => expect(document.title).toBe('(2) HELIOS'))
  expect(alertIcon()).not.toBeNull()

  unmount()
  expect(document.title).toBe('HELIOS')
  expect(alertIcon()).toBeNull()
})

it('does not ask for incidents a reader may not see', async () => {
  respond([], [{ id: 1 }])
  renderHook(() => useTabStatus(), { wrapper })
  await waitFor(() => expect(asked.some((url) => url.includes('/auth/me'))).toBe(true))
  await new Promise((resolve) => setTimeout(resolve, 20))
  expect(asked.some((url) => url.includes('/incidents'))).toBe(false)
  expect(document.title).toBe('HELIOS')
  expect(alertIcon()).toBeNull()
})
