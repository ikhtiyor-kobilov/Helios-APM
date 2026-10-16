import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, Route, Routes } from 'react-router'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { AuthProvider } from '../auth/AuthProvider'
import { Login } from './Login'

/*
 * The tunnel is replaced by a stand-in that shows what it was told and
 * holds the success sequence until the test lets it go — the timing itself is
 * WarpBackdrop's and is tested there. What is tested here is the contract:
 * the form reports its phase, keystrokes, and waits for the backdrop before
 * leaving, without ever depending on it.
 */
vi.mock('../login-warp/WarpBackdrop', () => ({
  WarpBackdrop: (props: { phase: string; pulse: number; onSettled: () => void }) => (
    <div data-testid="tunnel" data-phase={props.phase} data-pulse={props.pulse}>
      <button type="button" onClick={props.onSettled}>
        settle
      </button>
    </div>
  ),
}))

function jsonResponse(status: number, body: unknown): Response {
  return {
    ok: status >= 200 && status < 300,
    status,
    statusText: String(status),
    json: async () => body,
  } as Response
}

const editor = {
  user: { id: 1, email: 'editor@example.com', display_name: 'editor', role: 'editor', kind: 'user' },
  permissions: ['telemetry:read'],
  scope: { mode: 'all', services: [] },
  auth_enabled: true,
}

let fetchMock: ReturnType<typeof vi.fn>

beforeEach(() => {
  fetchMock = vi.fn()
  vi.stubGlobal('fetch', fetchMock)
  document.cookie = 'helios_csrf=csrf-value'
})

afterEach(() => {
  vi.unstubAllGlobals()
})

async function openLogin() {
  fetchMock.mockResolvedValueOnce(jsonResponse(401, { error: {} }))
  render(
    <MemoryRouter initialEntries={['/login?next=%2Fmap']}>
      <AuthProvider>
        <Routes>
          <Route path="/login" element={<Login />} />
          <Route path="/map" element={<div>the map</div>} />
        </Routes>
      </AuthProvider>
    </MemoryRouter>,
  )
  await screen.findByLabelText('Email')
}

const phase = () => screen.getByTestId('tunnel').getAttribute('data-phase')

async function signIn() {
  await userEvent.type(screen.getByLabelText('Email'), 'editor@example.com')
  await userEvent.type(screen.getByLabelText('Password'), 'a fine passphrase')
  await userEvent.click(screen.getByRole('button', { name: 'Sign in' }))
}

describe('Login and its tunnel', () => {
  it('tells the tunnel whether somebody is typing, and counts their keystrokes', async () => {
    await openLogin()
    expect(phase()).toBe('idle')

    await userEvent.type(screen.getByLabelText('Email'), 'abc')
    expect(phase()).toBe('focus')
    expect(Number(screen.getByTestId('tunnel').getAttribute('data-pulse'))).toBe(3)

    // Tabbing between the two fields is still typing; leaving the form is not.
    await userEvent.tab()
    expect(phase()).toBe('focus')
    await userEvent.click(document.body)
    expect(phase()).toBe('idle')
  })

  it('reports a refusal as an error phase', async () => {
    await openLogin()
    fetchMock.mockResolvedValueOnce(jsonResponse(401, { error: {} }))
    await signIn()

    await screen.findByRole('alert')
    expect(phase()).toBe('error')
  })

  it('stays on the tunnel until it has played, then goes where the visitor was going', async () => {
    await openLogin()
    fetchMock.mockResolvedValueOnce(jsonResponse(200, editor))
    await signIn()

    await waitFor(() => expect(phase()).toBe('success'))
    // Signed in by now — and still here, because the sequence has not ended.
    expect(screen.queryByText('the map')).not.toBeInTheDocument()

    await userEvent.click(screen.getByRole('button', { name: 'settle' }))
    await screen.findByText('the map')
  })

  it('lets an impatient key press skip the sequence', async () => {
    await openLogin()
    fetchMock.mockResolvedValueOnce(jsonResponse(200, editor))
    await signIn()
    await waitFor(() => expect(phase()).toBe('success'))

    await userEvent.keyboard('{Escape}')
    await screen.findByText('the map')
  })
})

describe('Login form', () => {
  it('shows the password on request and hides it again, without losing the label', async () => {
    await openLogin()
    const field = screen.getByLabelText('Password')
    expect(field).toHaveAttribute('type', 'password')

    await userEvent.click(screen.getByRole('button', { name: 'Show password' }))
    expect(field).toHaveAttribute('type', 'text')
    // The field keeps its name for autofill whichever way it is showing.
    expect(field).toHaveAttribute('autocomplete', 'current-password')

    await userEvent.click(screen.getByRole('button', { name: 'Hide password' }))
    expect(field).toHaveAttribute('type', 'password')
  })

  it('puts the password back behind dots when the form is sent', async () => {
    await openLogin()
    await userEvent.click(screen.getByRole('button', { name: 'Show password' }))
    fetchMock.mockResolvedValueOnce(jsonResponse(401, { error: {} }))
    await signIn()
    await screen.findByRole('alert')
    expect(screen.getByLabelText('Password')).toHaveAttribute('type', 'password')
  })

  it('reads as one heading and one form to a screen reader', async () => {
    await openLogin()
    expect(screen.getByRole('heading', { level: 1 })).toHaveTextContent('HELIOS')
    expect(screen.getByRole('form', { name: 'Sign in' })).toBeInTheDocument()
  })

  it('carries no copy beyond the brand and the form', async () => {
    await openLogin()
    expect(screen.queryByText(/Observability console/)).toBeNull()
    expect(screen.queryByText(/Every signal/)).toBeNull()
    expect(screen.queryByText(/Photosphere/)).toBeNull()
    expect(screen.queryByText(/No account\?/)).toBeNull()
  })
})
