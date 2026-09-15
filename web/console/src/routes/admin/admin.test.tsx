import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'

import { AuthProvider } from '../../auth/AuthProvider'
import { Invitations } from './Invitations'
import { Settings } from './Settings'
import { Registry } from './Registry'
import { Users } from './Users'
import { ConfirmProvider } from '../../ui/Confirm'

/*
 * The admin screens, through what each is actually for: an invitation link that
 * can only be read once, a retention change that has to reach storage, and a
 * registry that is filled in twenty rows at a time.
 */

function jsonResponse(status: number, body: unknown): Response {
  return { ok: status < 400, status, statusText: String(status), json: async () => body } as Response
}

let calls: { url: string; method: string; body: unknown }[]

const BASE_PERMISSIONS = [
  'users:read',
  'users:write',
  'settings:read',
  'settings:write',
  'services:read',
  'services:write',
]

function stub(
  handlers: { match: string; method?: string; body: unknown; status?: number }[],
  // Overridable because half of what the registry offers depends on it: the
  // purge button exists for an admin and must not exist for an editor, and a
  // fixed permission list could only ever test one of those.
  permissions: string[] = BASE_PERMISSIONS,
) {
  calls = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      const method = init?.method ?? 'GET'
      calls.push({ url, method, body: init?.body ? JSON.parse(String(init.body)) : undefined })
      if (url.includes('/auth/me')) {
        return jsonResponse(200, {
          user: { id: 1, email: 'admin@example.com', display_name: 'admin', role: 'admin', kind: 'user' },
          permissions,
          scope: { mode: 'all', services: [] },
          auth_enabled: true,
        })
      }
      for (const handler of handlers) {
        if (url.includes(handler.match) && (!handler.method || handler.method === method)) {
          return jsonResponse(handler.status ?? 200, handler.body)
        }
      }
      return jsonResponse(404, { error: { code: 'not_found', message: url } })
    }),
  )
}

/* With the ConfirmProvider, because the delete buttons on these pages ask
   before they act and the console draws that question itself now. Without it
   `useConfirm` falls back to the browser's `window.confirm`, which jsdom
   answers with `undefined` — every delete would silently do nothing. */
function renderPage(page: React.ReactNode) {
  return render(
    <MemoryRouter>
      <ConfirmProvider>
        <AuthProvider>{page}</AuthProvider>
      </ConfirmProvider>
    </MemoryRouter>,
  )
}

beforeEach(() => {
  document.cookie = 'helios_csrf=csrf-value'
})

afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

describe('invitations', () => {
  it('keeps the link on screen until it is dismissed, because it is shown once', async () => {
    stub([
      { match: '/admin/invitations', method: 'GET', body: { invitations: [] } },
      {
        match: '/admin/invitations',
        method: 'POST',
        body: {
          invitation: {
            id: 1,
            email: 'new@example.com',
            role: 'editor',
            status: 'pending',
            expires_at: '2026-09-10T00:00:00Z',
            created_at: '2026-09-03T00:00:00Z',
          },
          link_shown_once: '/invitations/tok3n',
        },
      },
    ])

    const user = userEvent.setup()
    renderPage(<Invitations />)

    await user.type(await screen.findByLabelText('Email to invite'), 'new@example.com')
    await user.click(screen.getByRole('button', { name: 'Invite' }))

    // Absolute, because the person receiving it is not on this page.
    const link = await screen.findByText(`${window.location.origin}/invitations/tok3n`)
    expect(link).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Dismiss' })).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Dismiss' }))
    await waitFor(() =>
      expect(screen.queryByText(`${window.location.origin}/invitations/tok3n`)).not.toBeInTheDocument(),
    )
  })
})

describe('settings', () => {
  const settings = {
    instance_name: 'HELIOS',
    otlp_http_endpoint: 'https://helios.example.com:4318',
    otlp_grpc_endpoint: 'helios.example.com:4317',
    default_environment: 'production',
    retention: { raw_days: 7, rollup_days: 30 },
  }

  it('says which tables a retention change reached', async () => {
    stub([
      { match: '/admin/settings', method: 'GET', body: { settings } },
      {
        match: '/admin/settings',
        method: 'PUT',
        body: {
          settings: { ...settings, retention: { raw_days: 14, rollup_days: 30 } },
          applied_to: ['spans', 'trace_index'],
        },
      },
    ])

    const user = userEvent.setup()
    renderPage(<Settings />)

    const raw = await screen.findByLabelText('Raw span retention (days)')
    await user.clear(raw)
    await user.type(raw, '14')
    await user.click(screen.getByRole('button', { name: /save settings/i }))

    expect(await screen.findByText(/Retention applied to spans, trace_index/)).toBeInTheDocument()

    const write = calls.find((call) => call.method === 'PUT')
    expect(write?.body).toMatchObject({ retention: { raw_days: 14 } })
  })

  it('shows the API refusal rather than pretending the write landed', async () => {
    stub([
      { match: '/admin/settings', method: 'GET', body: { settings } },
      {
        match: '/admin/settings',
        method: 'PUT',
        status: 502,
        body: { error: { code: 'unavailable', message: 'storage refused the new retention' } },
      },
    ])

    const user = userEvent.setup()
    renderPage(<Settings />)

    await user.click(await screen.findByRole('button', { name: /save settings/i }))
    expect(await screen.findByRole('alert')).toHaveTextContent('storage refused the new retention')
  })
})

describe('registry', () => {
  const entry = {
    id: 1,
    service: 'checkout',
    environment: 'production',
    display_name: '',
    team: '',
    tier: 3,
    repository_url: '',
    runbook_url: '',
    first_seen_at: '2026-09-01T10:00:00Z',
    last_seen_at: '2026-09-03T10:00:00Z',
  }

  it('saves a field on blur, so twenty services do not mean twenty forms', async () => {
    stub([
      { match: '/registry', method: 'GET', body: { services: [entry] } },
      { match: '/registry/checkout', method: 'PUT', body: { ...entry, team: 'Payments' } },
    ])

    const user = userEvent.setup()
    renderPage(<Registry />)

    const owner = await screen.findByLabelText('Owner of checkout')
    await user.type(owner, 'Payments')
    await user.tab()

    await waitFor(() => {
      const write = calls.find((call) => call.method === 'PUT')
      expect(write?.body).toMatchObject({ team: 'Payments', environment: 'production' })
    })
  })

  const retired = { ...entry, retired_at: '2026-09-14T09:00:00Z' }

  it('retires a service with one click, because retiring can be undone', async () => {
    stub([
      { match: '/registry', method: 'GET', body: { services: [entry] } },
      { match: '/registry/checkout', method: 'DELETE', body: retired },
    ])

    const user = userEvent.setup()
    renderPage(<Registry />)

    await user.click(await screen.findByRole('button', { name: 'Retire' }))

    await waitFor(() => {
      expect(calls.some((call) => call.method === 'DELETE' && call.url.includes('/registry/checkout'))).toBe(true)
    })
  })

  it('hides retired services until they are asked for', async () => {
    stub([{ match: '/registry', method: 'GET', body: { services: [] } }])

    const user = userEvent.setup()
    renderPage(<Registry />)

    // The default list is what this instance watches, so the flag is absent
    // rather than sent as a zero — the API reads its presence.
    await waitFor(() => expect(calls.some((call) => call.url.includes('/registry'))).toBe(true))
    expect(calls.find((call) => call.url.includes('/registry'))?.url).not.toContain('include_retired')

    await user.click(screen.getByRole('button', { name: 'Show retired' }))

    await waitFor(() => {
      expect(calls.some((call) => call.url.includes('include_retired=1'))).toBe(true)
    })
  })

  it('offers no purge without the permission for it', async () => {
    stub([{ match: '/registry', method: 'GET', body: { services: [retired] } }], BASE_PERMISSIONS)
    renderPage(<Registry />)

    // An editor may retire and may not purge. A button that is always there
    // and always answers 403 teaches an operator that the console is guessing.
    await waitFor(() => expect(screen.getByRole('button', { name: 'Restore' })).toBeInTheDocument())
    expect(screen.queryByRole('button', { name: 'Purge' })).not.toBeInTheDocument()
  })

  it('will not purge until the service name has been typed back', async () => {
    stub(
      [
        { match: '/registry', method: 'GET', body: { services: [retired] } },
        {
          match: '/registry/checkout/purge',
          method: 'POST',
          body: { service: 'checkout', environment: 'production', purged: ['spans', 'logs'], pending: true },
        },
      ],
      [...BASE_PERMISSIONS, 'services:purge'],
    )

    const user = userEvent.setup()
    renderPage(<Registry />)

    await user.click(await screen.findByRole('button', { name: 'Purge' }))

    const dialog = screen.getByRole('dialog')
    const confirm = within(dialog).getByRole('button', { name: 'Purge' })
    expect(confirm).toBeDisabled()

    // A near miss stays refused: this is the whole point of the control.
    await user.type(screen.getByLabelText('Type checkout to confirm'), 'chekout')
    expect(confirm).toBeDisabled()

    await user.clear(screen.getByLabelText('Type checkout to confirm'))
    await user.type(screen.getByLabelText('Type checkout to confirm'), 'checkout')
    expect(confirm).toBeEnabled()

    await user.click(confirm)
    await waitFor(() => {
      const purge = calls.find((call) => call.url.includes('/purge'))
      expect(purge?.body).toMatchObject({ confirm: 'checkout', environment: 'production' })
    })
  })

  it('says when a retired service is still sending', async () => {
    // Retiring hides a service; it does not stop its collector. A row that
    // reads "retired" beside traffic still arriving is the thing an operator
    // has to be told, not the thing the console should smooth over.
    stub([
      {
        match: '/registry',
        method: 'GET',
        body: { services: [{ ...retired, last_seen_at: new Date().toISOString() }] },
      },
    ])
    renderPage(<Registry />)

    expect(await screen.findByText('still sending')).toBeInTheDocument()
  })
})

describe('users', () => {
  /*
   * The add-user form was four controls carrying a placeholder and nothing
   * else — and a role `<select>` carrying not even that. A placeholder is not
   * a name: it is gone the moment somebody types, and half the screen readers
   * in use never announce it at all. So this asks for each control by the name
   * a person would use, which is the only way to find out whether it has one.
   */
  it('gives every control in the add-user form a name of its own', async () => {
    stub([{ match: '/admin/users', body: { users: [] } }])
    renderPage(<Users />)

    await waitFor(() => expect(screen.getByRole('button', { name: 'Add user' })).toBeInTheDocument())

    expect(screen.getByLabelText('Email')).toHaveAttribute('type', 'email')
    expect(screen.getByLabelText('Display name')).toBeInTheDocument()
    expect(screen.getByLabelText('Role')).toBeInTheDocument()
    expect(screen.getByLabelText('Password')).toHaveAttribute('type', 'password')
  })

  /*
   * Deleting a user used to be `window.confirm`, which is drawn by the browser
   * and therefore untranslatable, unstyleable, and — in a headless test —
   * unanswerable. These two say the question is the console's own now: it can
   * be read, and saying no has to actually stop the delete.
   */
  it('asks before it deletes, in the console rather than in the browser', async () => {
    const user = userEvent.setup()
    stub([
      {
        match: '/admin/users',
        body: {
          users: [
            {
              id: 2, email: 'oncall@example.com', display_name: 'oncall', role: 'editor',
              is_active: true, scope_mode: 'all',
            },
          ],
        },
      },
    ])
    renderPage(<Users />)

    await user.click(await screen.findByRole('button', { name: 'Delete' }))

    const dialog = screen.getByRole('dialog')
    expect(dialog).toHaveTextContent('Delete oncall@example.com?')
    expect(within(dialog).getByRole('button', { name: 'Delete user' })).toBeInTheDocument()
  })

  it('does not delete the user whose question was answered no', async () => {
    const user = userEvent.setup()
    stub([
      {
        match: '/admin/users',
        body: {
          users: [
            {
              id: 2, email: 'oncall@example.com', display_name: 'oncall', role: 'editor',
              is_active: true, scope_mode: 'all',
            },
          ],
        },
      },
    ])
    renderPage(<Users />)

    await user.click(await screen.findByRole('button', { name: 'Delete' }))
    await user.click(screen.getByRole('button', { name: 'Cancel' }))

    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(calls.some((call) => call.method === 'DELETE')).toBe(false)
  })
})
