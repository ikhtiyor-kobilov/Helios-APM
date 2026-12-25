import { afterEach, describe, expect, it, vi } from 'vitest'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, Route, Routes } from 'react-router'

import { AcceptInvitation } from './AcceptInvitation'

/*
 * The page an invited person opens before they have an account: what it tells
 * them about the invitation, what it says when the link is no good, and where
 * it sends them once the account exists.
 */

function jsonResponse(status: number, body: unknown): Response {
  return { ok: status < 400, status, statusText: String(status), json: async () => body } as Response
}

let posted: { url: string; body: unknown }[]

function stub({ invitation = 200, accept = 200 }: { invitation?: number; accept?: number } = {}) {
  posted = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      if ((init?.method ?? 'GET') === 'POST') {
        posted.push({ url, body: JSON.parse(String(init?.body)) })
        if (accept !== 200) {
          return jsonResponse(accept, { error: { code: 'conflict', message: 'that email already has an account' } })
        }
        return jsonResponse(200, { email: 'new@example.com', role: 'editor' })
      }
      if (invitation !== 200) {
        return jsonResponse(invitation, { error: { code: 'not_found', message: 'no such invitation' } })
      }
      return jsonResponse(200, { email: 'new@example.com', role: 'editor', expires_at: '2026-12-04T00:00:00Z' })
    }),
  )
}

function renderPage() {
  return render(
    <MemoryRouter initialEntries={['/invitations/tok3n']}>
      <Routes>
        <Route path="/invitations/:token" element={<AcceptInvitation />} />
        <Route path="/login" element={<p>login page</p>} />
      </Routes>
    </MemoryRouter>,
  )
}

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('accepting an invitation', () => {
  // The role was printed as the API spells it ("editor"), in every language.
  it('names the role in the reader’s words', async () => {
    stub()
    renderPage()

    expect(await screen.findByText(/with the Editor role/)).toBeInTheDocument()
    expect(screen.getByText('new@example.com')).toBeInTheDocument()
  })

  // A refused link said "Checking the link…" under its own error, for good.
  it('stops checking once the link is refused', async () => {
    stub({ invitation: 404 })
    renderPage()

    expect(await screen.findByRole('alert')).toHaveTextContent('This invitation link is not valid')
    expect(screen.queryByText('Checking the link…')).not.toBeInTheDocument()
    // Nor a form it could never send: the way on is the sign-in page.
    expect(screen.queryByRole('button', { name: 'Create my account' })).not.toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Go to sign in' })).toBeInTheDocument()
  })

  it('creates the account and sends them to sign in, not signed in', async () => {
    const user = userEvent.setup()
    stub()
    renderPage()
    await screen.findByText(/with the Editor role/)

    await user.type(screen.getByLabelText('Your name'), 'New Person')
    await user.type(screen.getByLabelText('Password'), 'a long passphrase here')
    await user.click(screen.getByRole('button', { name: 'Create my account' }))

    expect(await screen.findByRole('heading', { name: 'Account ready' })).toBeInTheDocument()
    expect(posted).toEqual([
      { url: '/api/v1/invitations/tok3n/accept', body: { display_name: 'New Person', password: 'a long passphrase here' } },
    ])
    await user.click(screen.getByRole('link', { name: 'Go to sign in' }))
    expect(screen.getByText('login page')).toBeInTheDocument()
  })

  it('says why the account could not be made, and keeps the form', async () => {
    const user = userEvent.setup()
    stub({ accept: 409 })
    renderPage()
    await screen.findByText(/with the Editor role/)

    await user.type(screen.getByLabelText('Password'), 'a long passphrase here')
    await user.click(screen.getByRole('button', { name: 'Create my account' }))

    expect(await screen.findByRole('alert')).toHaveTextContent('that email already has an account')
    expect(screen.getByRole('button', { name: 'Create my account' })).toBeEnabled()
  })
})
