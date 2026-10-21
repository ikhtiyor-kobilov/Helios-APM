import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router'

import { AuthProvider, useAuth } from './AuthProvider'
import { RequireAuth, RequirePermission } from './guards'
import { Login } from '../routes/Login'
import { SESSION_ENDED_EVENT, apiGet, apiPost, csrfToken } from '../lib/api'

/** A principal as /auth/me sends one. */
function principal(role = 'viewer', permissions = ['telemetry:read']) {
  return {
    user: { id: 1, email: `${role}@example.com`, display_name: role, role, kind: 'user' },
    permissions,
    scope: { mode: 'all', services: [] },
    auth_enabled: true,
  }
}

function jsonResponse(status: number, body: unknown): Response {
  return {
    ok: status >= 200 && status < 300,
    status,
    statusText: String(status),
    json: async () => body,
  } as Response
}

let fetchMock: ReturnType<typeof vi.fn>

beforeEach(() => {
  fetchMock = vi.fn()
  vi.stubGlobal('fetch', fetchMock)
  document.cookie = 'helios_csrf=csrf-value'
})

afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

function Probe() {
  const { principal: p, can, unreachable } = useAuth()
  return (
    <div>
      <span data-testid="who">{p ? p.user.email : 'anonymous'}</span>
      <span data-testid="admin">{can('users:write') ? 'yes' : 'no'}</span>
      <span data-testid="reach">{unreachable ? 'unreachable' : 'reachable'}</span>
    </div>
  )
}

/** Renders the router's query string, so a redirect can be asserted on.
 *  MemoryRouter never touches window.location. */
function LocationProbe() {
  const { search } = useLocation()
  return <span data-testid="where">{search}</span>
}

describe('AuthProvider', () => {
  it('loads the principal at boot', async () => {
    fetchMock.mockResolvedValueOnce(jsonResponse(200, principal('editor', ['telemetry:read'])))

    render(
      <MemoryRouter>
        <AuthProvider>
          <Probe />
        </AuthProvider>
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByTestId('who')).toHaveTextContent('editor@example.com'))
    // The console renders what the API said this principal holds rather than
    // deriving it from the role, so a second copy of the matrix cannot drift.
    expect(screen.getByTestId('admin')).toHaveTextContent('no')
  })

  it('treats a 401 at boot as anonymous rather than an error', async () => {
    fetchMock.mockResolvedValueOnce(jsonResponse(401, { error: { code: 'unauthenticated' } }))

    render(
      <MemoryRouter>
        <AuthProvider>
          <Probe />
        </AuthProvider>
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByTestId('who')).toHaveTextContent('anonymous'))
    expect(screen.getByTestId('reach')).toHaveTextContent('reachable')
  })

  it('does not mistake a broken API for a signed-out visitor', async () => {
    fetchMock.mockResolvedValueOnce(jsonResponse(500, { error: { code: 'internal' } }))

    render(
      <MemoryRouter>
        <AuthProvider>
          <Probe />
        </AuthProvider>
      </MemoryRouter>,
    )

    // Otherwise every API restart signs the whole building out.
    await waitFor(() => expect(screen.getByTestId('reach')).toHaveTextContent('unreachable'))
  })

  it('drops the principal when the session is reported over', async () => {
    fetchMock.mockResolvedValueOnce(jsonResponse(200, principal()))

    render(
      <MemoryRouter>
        <AuthProvider>
          <Probe />
        </AuthProvider>
      </MemoryRouter>,
    )
    await waitFor(() => expect(screen.getByTestId('who')).toHaveTextContent('viewer@example.com'))

    // Any call can be the one that discovers it, so the discovery is broadcast
    // and listened for once rather than handled by every caller.
    await act(async () => {
      window.dispatchEvent(new CustomEvent(SESSION_ENDED_EVENT))
    })

    expect(screen.getByTestId('who')).toHaveTextContent('anonymous')
  })
})

describe('RequireAuth', () => {
  it('sends an anonymous visitor to the login screen, keeping where they were going', async () => {
    fetchMock.mockResolvedValue(jsonResponse(401, { error: { code: 'unauthenticated' } }))

    render(
      <MemoryRouter initialEntries={['/traces?service=checkout']}>
        <AuthProvider>
          <Routes>
            <Route path="/login" element={<LocationProbe />} />
            <Route
              path="/traces"
              element={
                <RequireAuth>
                  <div>traces</div>
                </RequireAuth>
              }
            />
          </Routes>
        </AuthProvider>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByTestId('where')).toHaveTextContent('next=%2Ftraces%3Fservice%3Dcheckout'),
    )
  })

  it('renders the page for a signed-in visitor', async () => {
    fetchMock.mockResolvedValue(jsonResponse(200, principal()))

    render(
      <MemoryRouter initialEntries={['/traces']}>
        <AuthProvider>
          <Routes>
            <Route
              path="/traces"
              element={
                <RequireAuth>
                  <div>traces</div>
                </RequireAuth>
              }
            />
          </Routes>
        </AuthProvider>
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByText('traces')).toBeInTheDocument())
  })
})

describe('RequirePermission', () => {
  it('hides what the principal cannot use', async () => {
    fetchMock.mockResolvedValue(jsonResponse(200, principal('viewer', ['telemetry:read'])))

    render(
      <MemoryRouter>
        <AuthProvider>
          <RequirePermission permission="users:write">
            <button type="button">Add user</button>
          </RequirePermission>
        </AuthProvider>
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.queryByText('Add user')).not.toBeInTheDocument())
  })
})

describe('Login', () => {
  it('signs in and returns to where the visitor was going', async () => {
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

    await screen.findByLabelText('Work email')
    fetchMock.mockResolvedValueOnce(jsonResponse(200, principal('editor')))

    await userEvent.type(screen.getByLabelText('Work email'), 'editor@example.com')
    await userEvent.type(screen.getByLabelText('Password'), 'a fine passphrase')
    await userEvent.click(screen.getByRole('button', { name: 'Sign in' }))

    await waitFor(() => expect(screen.getByText('the map')).toBeInTheDocument())
  })

  it('says what to do about each way a login is refused', async () => {
    fetchMock.mockResolvedValueOnce(jsonResponse(401, { error: {} }))

    render(
      <MemoryRouter initialEntries={['/login']}>
        <AuthProvider>
          <Login />
        </AuthProvider>
      </MemoryRouter>,
    )

    await screen.findByLabelText('Work email')
    fetchMock.mockResolvedValueOnce(jsonResponse(429, { error: { code: 'rate_limited' } }))

    await userEvent.type(screen.getByLabelText('Work email'), 'someone@example.com')
    await userEvent.type(screen.getByLabelText('Password'), 'a fine passphrase')
    await userEvent.click(screen.getByRole('button', { name: 'Sign in' }))

    const alert = await screen.findByRole('alert')
    expect(alert.textContent).toMatch(/wait a minute/i)
  })
})

describe('the transport', () => {
  it('reads the CSRF cookie the server set', () => {
    expect(csrfToken()).toBe('csrf-value')
  })

  it('sends the CSRF header on a write and not on a read', async () => {
    fetchMock.mockResolvedValue(jsonResponse(200, {}))

    await apiGet('/services')
    const readHeaders = (fetchMock.mock.calls[0][1] as RequestInit).headers as Record<string, string>
    expect(readHeaders['X-Helios-CSRF']).toBeUndefined()

    await apiPost('/rca', {})
    const writeHeaders = (fetchMock.mock.calls[1][1] as RequestInit).headers as Record<string, string>
    expect(writeHeaders['X-Helios-CSRF']).toBe('csrf-value')
  })

  it('announces the end of the session when the API answers 401', async () => {
    const seen: string[] = []
    window.addEventListener(SESSION_ENDED_EVENT, () => seen.push('ended'))
    fetchMock.mockResolvedValue(jsonResponse(401, { error: { code: 'unauthenticated' } }))

    await expect(apiGet('/services')).rejects.toThrow()
    expect(seen).toEqual(['ended'])
  })

  it('does not ask a 204 for a JSON body', async () => {
    fetchMock.mockResolvedValue({
      ok: true,
      status: 204,
      statusText: 'No Content',
      json: async () => {
        throw new Error('a 204 has no body')
      },
    } as unknown as Response)

    await expect(apiPost('/auth/logout', {})).resolves.toBeNull()
  })
})
