import { afterEach, describe, expect, it, vi } from 'vitest'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'

import { AuthProvider } from '../auth/AuthProvider'
import { I18nProvider } from '../i18n/I18nProvider'
import { RetiredNote } from './RetiredNote'

function stub(permissions: string[]) {
  const calls: string[] = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      calls.push(`${init?.method ?? 'GET'} ${url}`)
      const body = url.includes('/auth/me')
        ? { user: { id: 1, email: 'a@b.c', role: 'admin', kind: 'user' }, permissions, scope: { mode: 'all', services: [] }, auth_enabled: true }
        : { service: 'storefront', environment: 'practice' }
      return { ok: true, status: 200, statusText: '200', json: async () => body } as Response
    }),
  )
  return calls
}

function show(onRestored = () => {}) {
  render(
    <I18nProvider initial="en">
      <AuthProvider>
        <RetiredNote retired={[{ service: 'storefront', environment: 'practice' }]} onRestored={onRestored} />
      </AuthProvider>
    </I18nProvider>,
  )
}

afterEach(() => vi.unstubAllGlobals())

describe('RetiredNote', () => {
  it('names the retired service that still sends, and restores it for whoever may', async () => {
    const calls = stub(['services:write'])
    const restored = vi.fn()
    show(restored)

    expect(screen.getByRole('note')).toHaveTextContent('Retired, but still sending telemetry: storefront')
    await userEvent.click(await screen.findByRole('button', { name: 'Restore storefront · practice' }))
    await waitFor(() => expect(restored).toHaveBeenCalled())
    expect(calls.some((c) => c.startsWith('POST') && c.includes('/registry/storefront/restore') && c.includes('env=practice'))).toBe(true)
  })

  it('offers no restore to a reader', async () => {
    stub(['services:read'])
    show()
    expect(await screen.findByRole('note')).toBeInTheDocument()
    await waitFor(() => expect(screen.queryByRole('button')).not.toBeInTheDocument())
  })
})
