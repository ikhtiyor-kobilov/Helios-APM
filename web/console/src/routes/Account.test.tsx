import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'

import { AuthProvider } from '../auth/AuthProvider'
import { ConfirmProvider } from '../ui/Confirm'
import { Account, describeAgent } from './Account'

/*
 * The account page, through what it is for: a password change that never
 * leaves the browser when it cannot succeed, and sessions that can be ended
 * one at a time — except the one in use, which is what signing out is for.
 */

function jsonResponse(status: number, body: unknown): Response {
  return { ok: status < 400, status, statusText: String(status), json: async () => body } as Response
}

let calls: { url: string; method: string; body: unknown }[]
let prefs: Record<string, unknown>

const CHROME_WINDOWS =
  'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0 Safari/537.36'
const FIREFOX_LINUX = 'Mozilla/5.0 (X11; Linux x86_64; rv:131.0) Gecko/20100101 Firefox/131.0'

function stub(kind: 'user' | 'api_key' = 'user', passwordStatus = 204, extraSessions = 0) {
  calls = []
  prefs = { watchlist: ['orders'] }
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      const method = init?.method ?? 'GET'
      calls.push({ url, method, body: init?.body ? JSON.parse(String(init.body)) : undefined })
      if (url.includes('/auth/me')) {
        return jsonResponse(200, {
          user: { id: 1, email: 'ada@example.com', display_name: 'Ada', role: 'editor', kind },
          permissions: [],
          scope: { mode: 'all', services: [] },
          auth_enabled: true,
        })
      }
      if (url.includes('/auth/preferences')) {
        if (method === 'PUT') {
          prefs = JSON.parse(String(init!.body))
          return jsonResponse(200, prefs)
        }
        return jsonResponse(200, prefs)
      }
      if (url.includes('/auth/sessions') && method === 'GET') {
        return jsonResponse(200, {
          sessions: [
            { id: 7, user_agent: CHROME_WINDOWS, ip: '10.0.0.5', created_at: '2026-10-01T00:00:00Z',
              last_seen_at: '2026-10-07T00:00:00Z', expires_at: '2026-11-01T00:00:00Z', current: true },
            { id: 8, user_agent: FIREFOX_LINUX, ip: '10.0.0.9', created_at: '2026-10-02T00:00:00Z',
              last_seen_at: '2026-10-06T00:00:00Z', expires_at: '2026-11-02T00:00:00Z', current: false },
            ...Array.from({ length: extraSessions }, (_, i) => ({
              id: 100 + i, user_agent: 'Python-urllib/3.12', ip: '127.0.0.1', created_at: '2026-10-02T00:00:00Z',
              last_seen_at: '2026-10-06T00:00:00Z', expires_at: '2026-11-02T00:00:00Z', current: false,
            })),
          ],
        })
      }
      if (url.includes('/auth/sessions') && method === 'DELETE') {
        return { ok: true, status: 204, statusText: '204', json: async () => null } as Response
      }
      if (url.includes('/auth/password')) {
        if (passwordStatus === 204) {
          return { ok: true, status: 204, statusText: '204', json: async () => null } as Response
        }
        return jsonResponse(passwordStatus, {
          error: { code: 'bad_request', message: 'the current password is wrong' },
        })
      }
      return jsonResponse(404, { error: { code: 'not_found', message: url } })
    }),
  )
}

function renderPage(tab = 'security') {
  return render(
    <MemoryRouter initialEntries={[`/account?tab=${tab}`]}>
      <ConfirmProvider>
        <AuthProvider>
          <Account />
        </AuthProvider>
      </ConfirmProvider>
    </MemoryRouter>,
  )
}

beforeEach(() => {
  document.cookie = 'sirius_csrf=csrf-value'
})

afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

describe('password', () => {
  it('refuses two different new passwords without asking the server', async () => {
    stub()
    const user = userEvent.setup()
    renderPage()

    await user.type(await screen.findByLabelText('Current password'), 'old-password-123')
    await user.type(screen.getByLabelText('New password'), 'a-long-new-passphrase')
    await user.type(screen.getByLabelText('Repeat new password'), 'a-different-passphrase')
    await user.click(screen.getByRole('button', { name: 'Change password' }))

    expect(await screen.findByRole('alert')).toHaveTextContent('not the same')
    expect(calls.some((call) => call.url.includes('/auth/password'))).toBe(false)
  })

  it('sends both passwords and clears the form', async () => {
    stub()
    const user = userEvent.setup()
    renderPage()

    await user.type(await screen.findByLabelText('Current password'), 'old-password-123')
    await user.type(screen.getByLabelText('New password'), 'a-long-new-passphrase')
    await user.type(screen.getByLabelText('Repeat new password'), 'a-long-new-passphrase')
    await user.click(screen.getByRole('button', { name: 'Change password' }))

    await waitFor(() => expect(screen.getByLabelText('New password')).toHaveValue(''))
    const sent = calls.find((call) => call.url.includes('/auth/password'))
    expect(sent?.method).toBe('POST')
    expect(sent?.body).toEqual({ current_password: 'old-password-123', new_password: 'a-long-new-passphrase' })
  })

  it('shows the server’s refusal', async () => {
    stub('user', 400)
    const user = userEvent.setup()
    renderPage()

    await user.type(await screen.findByLabelText('Current password'), 'wrong-password-1')
    await user.type(screen.getByLabelText('New password'), 'a-long-new-passphrase')
    await user.type(screen.getByLabelText('Repeat new password'), 'a-long-new-passphrase')
    await user.click(screen.getByRole('button', { name: 'Change password' }))

    expect(await screen.findByRole('alert')).toHaveTextContent('the current password is wrong')
  })
})

describe('sessions', () => {
  it('ends another session, and offers no button for this one', async () => {
    stub()
    const user = userEvent.setup()
    renderPage()

    const current = (await screen.findByText('Chrome · Windows')).closest('tr')!
    expect(within(current).queryByRole('button')).not.toBeInTheDocument()
    expect(within(current).getByText('This browser')).toBeInTheDocument()

    const other = screen.getByText('Firefox · Linux').closest('tr')!
    await user.click(within(other).getByRole('button', { name: 'Sign out' }))
    const dialog = await screen.findByRole('dialog')
    await user.click(within(dialog).getByRole('button', { name: 'Sign out' }))

    await waitFor(() =>
      expect(calls.some((call) => call.method === 'DELETE' && call.url.endsWith('/auth/sessions/8'))).toBe(true),
    )
  })
})

describe('sessions, all at once', () => {
  it('lists ten and the rest on asking, so the button is not a long scroll away', async () => {
    stub('user', 204, 20)
    const user = userEvent.setup()
    renderPage()
    await user.click(await screen.findByRole('button', { name: 'Show all 22' }))
    expect(screen.getAllByText('Python-urllib')).toHaveLength(20)
  })

  it('signs out every other browser and keeps this one', async () => {
    stub()
    const user = userEvent.setup()
    renderPage()

    await user.click(await screen.findByRole('button', { name: 'Sign out everywhere else' }))
    const dialog = await screen.findByRole('dialog')
    await user.click(within(dialog).getByRole('button', { name: 'Sign out everywhere else' }))

    // One request for all of them, not one per session.
    await waitFor(() => expect(calls.some((call) => call.method === 'DELETE' && call.url.endsWith('/auth/sessions'))).toBe(true))
    expect(calls.filter((call) => call.method === 'DELETE')).toHaveLength(1)
  })
})

describe('preferences', () => {
  it('saves a choice as it is made, says so, and keeps the stars', async () => {
    stub()
    const user = userEvent.setup()
    renderPage('appearance')

    await user.click(await screen.findByRole('radio', { name: /Compact/ }))
    expect(await screen.findByText(/✓ Saved/)).toBeInTheDocument()
    const put = calls.filter((call) => call.method === 'PUT' && call.url.includes('/auth/preferences')).at(-1)
    expect(put?.body).toEqual({ watchlist: ['orders'], density: 'compact' })
    expect(document.documentElement.dataset.density).toBe('compact')

    await user.click(screen.getByRole('switch', { name: /Less motion/ }))
    await waitFor(() => expect(document.documentElement.dataset.motion).toBe('reduce'))
    expect(screen.getByRole('switch', { name: /Less motion/ })).toHaveAttribute('aria-checked', 'true')
  })

  it('opens quiet hours at a sensible night and saves both ends', async () => {
    stub()
    const user = userEvent.setup()
    renderPage('notifications')

    await user.click(await screen.findByRole('switch', { name: /Quiet hours/ }))
    await waitFor(() => expect(prefs).toMatchObject({ quiet_from: '22:00', quiet_to: '07:00' }))
    expect(screen.getByLabelText('From')).toHaveValue('22:00')
  })

  it('opens on the tab a link names', async () => {
    stub()
    renderPage('keys')
    expect(await screen.findByRole('tab', { name: 'Keyboard', selected: true })).toBeInTheDocument()
    expect(screen.getByText('Ctrl')).toBeInTheDocument()
  })
})

afterEach(() => {
  delete document.documentElement.dataset.density
  delete document.documentElement.dataset.motion
})

it('tells an API key it has neither', async () => {
  stub('api_key')
  renderPage()
  expect(await screen.findByText(/API key/)).toBeInTheDocument()
  expect(screen.queryByLabelText('Current password')).not.toBeInTheDocument()
})

it('names a browser by what somebody recognises', () => {
  expect(describeAgent(CHROME_WINDOWS)).toBe('Chrome · Windows')
  expect(describeAgent(FIREFOX_LINUX)).toBe('Firefox · Linux')
  expect(describeAgent('')).toBe('—')
  expect(describeAgent('curl/8.0')).toBe('curl')
  expect(describeAgent('Python-urllib/3.12')).toBe('Python-urllib')
})
