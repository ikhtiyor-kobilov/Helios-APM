import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'

import { AuthProvider } from '../auth/AuthProvider'
import { QueryProvider } from '../state/query'
import { Traces } from './Traces'

/*
 * The trace list's attribute search: "the trace where user 42 got the error"
 * is a span attribute, and the list had no way to ask for one.
 */

function jsonResponse(status: number, body: unknown): Response {
  return { ok: status < 400, status, statusText: String(status), json: async () => body } as Response
}

let urls: string[]

beforeEach(() => {
  urls = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      urls.push(url)
      if (url.includes('/auth/me')) {
        return jsonResponse(200, {
          user: { id: 1, email: 'sre@example.com', display_name: 'sre', role: 'admin', kind: 'user' },
          permissions: ['telemetry:read'],
          scope: { mode: 'all', services: [] },
          auth_enabled: true,
        })
      }
      if (url.includes('/traces')) return jsonResponse(200, { range: {}, traces: [] })
      return jsonResponse(200, {})
    }),
  )
})

afterEach(() => vi.unstubAllGlobals())

function renderTraces(entry = '/traces') {
  return render(
    <MemoryRouter initialEntries={[entry]}>
      <AuthProvider>
        <QueryProvider>
          <Traces />
        </QueryProvider>
      </AuthProvider>
    </MemoryRouter>,
  )
}

const traceURLs = () => urls.filter((url) => url.includes('/traces'))

describe('Traces', () => {
  it('searches by a span attribute typed as key=value', async () => {
    renderTraces()

    await userEvent.type(await screen.findByLabelText('Search'), 'user.id=42{Enter}')

    await waitFor(() => {
      expect(traceURLs().at(-1)).toContain('attr=user.id%3D42')
    })
  })

  it('searches by plain words, for people who do not know attribute keys', async () => {
    renderTraces('/traces?attr=tenant%3Dacme')

    const box = await screen.findByLabelText('Search')
    await userEvent.clear(box)
    await userEvent.type(box, 'SET checkout{Enter}')

    await waitFor(() => {
      expect(traceURLs().at(-1)).toContain('q=SET+checkout')
    })
    // The words replace the exact filter rather than narrowing it.
    expect(traceURLs().at(-1)).not.toContain('attr=')
  })

  it('asks for the slowest traces of the window, not the newest sorted by duration', async () => {
    renderTraces()
    await waitFor(() => {
      expect(traceURLs().at(-1)).toContain('order=duration')
    })
  })

  it('lists the newest when asked, which is the store default', async () => {
    renderTraces()
    await userEvent.click(await screen.findByRole('combobox', { name: 'Order' }))
    await userEvent.click(await screen.findByRole('option', { name: /Newest/ }))
    await waitFor(() => {
      expect(traceURLs().at(-1)).not.toContain('order=')
    })
  })

  it('reads the attribute from a link, which is how a span sends people here', async () => {
    renderTraces('/traces?attr=tenant%3Dacme')

    await waitFor(() => {
      expect(traceURLs().at(-1)).toContain('attr=tenant%3Dacme')
    })
    expect(screen.getByLabelText('Search')).toHaveValue('tenant=acme')
  })
})
