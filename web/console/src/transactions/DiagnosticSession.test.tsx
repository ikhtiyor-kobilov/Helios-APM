import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { I18nProvider } from '../i18n/I18nProvider'
import { ToastProvider } from '../ui/Toast'
import type { DiagnosticSession as Session } from '../lib/api'
import { DiagnosticSession } from './DiagnosticSession'

/*
 * A diagnostic session from the transaction's own page: start one, see that
 * it runs and until when, stop it — and be told when sampling is off and a
 * session would change nothing.
 */

let calls: { url: string; method: string; body: unknown }[] = []

function stub(list: { sessions: Session[]; sampling: boolean }) {
  calls = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      const method = init?.method ?? 'GET'
      const body = init?.body ? JSON.parse(String(init.body)) : undefined
      calls.push({ url, method, body })
      if (method === 'POST') {
        const started = { id: 7, note: '', starts_at: new Date().toISOString(), ends_at: new Date(Date.now() + 15 * 60e3).toISOString(), ...body }
        list = { ...list, sessions: [started] }
        return { ok: true, status: 201, statusText: '', json: async () => started } as Response
      }
      if (method === 'DELETE') {
        list = { ...list, sessions: [] }
        return { ok: true, status: 204, statusText: '', json: async () => null } as Response
      }
      return { ok: true, status: 200, statusText: '', json: async () => list } as Response
    }),
  )
}

afterEach(() => vi.unstubAllGlobals())

function show(mayEdit = true) {
  render(
    <I18nProvider initial="en">
      <ToastProvider>
        <DiagnosticSession service="checkout" transaction="POST /checkout" mayEdit={mayEdit} />
      </ToastProvider>
    </I18nProvider>,
  )
}

describe('DiagnosticSession', () => {
  it('starts a session for the transaction, then shows it running and stops it', async () => {
    stub({ sessions: [], sampling: true })
    show()
    await userEvent.click(await screen.findByRole('button', { name: 'Keep every trace' }))
    await waitFor(() => expect(calls.some((c) => c.method === 'POST')).toBe(true))
    expect(calls.find((c) => c.method === 'POST')!.body).toEqual({ service: 'checkout', transaction: 'POST /checkout', minutes: 15 })

    expect(await screen.findByText(/Keeping every trace until/)).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'Stop' }))
    await waitFor(() => expect(calls.find((c) => c.method === 'DELETE')?.url).toContain('/diagnostic-sessions/7'))
    expect(await screen.findByRole('button', { name: 'Keep every trace' })).toBeInTheDocument()
  })

  it('ignores another transaction’s session', async () => {
    stub({
      sessions: [{ id: 2, service: 'checkout', transaction: 'GET /cart', note: '', starts_at: '', ends_at: new Date(Date.now() + 60e3).toISOString() }],
      sampling: true,
    })
    show()
    expect(await screen.findByRole('button', { name: 'Keep every trace' })).toBeInTheDocument()
  })

  it('says a session would change nothing when sampling is off', async () => {
    stub({ sessions: [], sampling: false })
    show()
    expect(await screen.findByText(/Sampling is off/)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Keep every trace' })).not.toBeInTheDocument()
  })

  it('shows a running session to a reader who may not stop it', async () => {
    stub({
      sessions: [{ id: 2, service: 'checkout', transaction: 'POST /checkout', note: '', starts_at: '', ends_at: new Date(Date.now() + 60e3).toISOString() }],
      sampling: true,
    })
    show(false)
    expect(await screen.findByText(/Keeping every trace until/)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Stop' })).not.toBeInTheDocument()
  })
})
