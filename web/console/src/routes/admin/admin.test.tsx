import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, Route, Routes } from 'react-router'

import { AuthProvider } from '../../auth/AuthProvider'
import { Invitations } from './Invitations'
import { Settings } from './Settings'
import { AdminHome } from './AdminHome'
import { ApiKeys } from './ApiKeys'
import { Audit } from './Audit'
import { AdminLayout } from './AdminLayout'
import { Registry } from './Registry'
import { Teams } from './Teams'
import { Users } from './Users'
import { ConfirmProvider } from '../../ui/Confirm'
import { ToastProvider } from '../../ui/Toast'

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
  document.cookie = 'sirius_csrf=csrf-value'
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

    await user.click(await screen.findByRole('button', { name: 'Invite someone' }))
    const sheet = await screen.findByRole('dialog', { name: 'Invite someone' })
    await user.type(within(sheet).getByLabelText('Email to invite'), 'new@example.com')
    await user.click(within(sheet).getByRole('radio', { name: /Editor/ }))
    await user.click(within(sheet).getByRole('button', { name: 'Invite' }))

    // Absolute, because the person receiving it is not on this page.
    const link = await screen.findByText(`${window.location.origin}/invitations/tok3n`)
    expect(link).toBeInTheDocument()
    expect(calls.find((call) => call.method === 'POST')?.body).toEqual({ email: 'new@example.com', role: 'editor' })
    expect(screen.getByRole('button', { name: 'Dismiss' })).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Dismiss' }))
    await waitFor(() =>
      expect(screen.queryByText(`${window.location.origin}/invitations/tok3n`)).not.toBeInTheDocument(),
    )
  })
})

describe('withdrawing an invitation', () => {
  it('asks first, because the link already sent stops working', async () => {
    const pending = { id: 4, email: 'late@example.com', role: 'viewer', status: 'pending', expires_at: '2099-01-01T00:00:00Z', created_at: '2026-12-01T00:00:00Z' }
    stub([
      { match: '/admin/invitations/4', method: 'DELETE', body: {} },
      { match: '/admin/invitations', method: 'GET', body: { invitations: [pending] } },
    ])
    const user = userEvent.setup()
    renderPage(<Invitations />)

    await user.click(await screen.findByRole('button', { name: 'Withdraw' }))
    const dialog = await screen.findByRole('dialog', { name: /Withdraw the invitation/ })
    expect(dialog).toHaveTextContent('late@example.com')
    expect(calls.some((call) => call.method === 'DELETE')).toBe(false)

    await user.click(within(dialog).getByRole('button', { name: 'Withdraw' }))
    await waitFor(() => expect(calls.some((call) => call.method === 'DELETE' && call.url.includes('/admin/invitations/4'))).toBe(true))
  })
})

describe('settings', () => {
  const settings = {
    instance_name: 'SIRIUS',
    otlp_http_endpoint: 'https://sirius.example.com:4318',
    otlp_grpc_endpoint: 'sirius.example.com:4317',
    default_environment: 'production',
    retention: { raw_days: 7, rollup_days: 30 },
  }

  it('shows the change before it is sent, then which tables it reached', async () => {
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
    expect(screen.queryByRole('region', { name: /unsaved/i })).not.toBeInTheDocument()
    await user.clear(raw)
    await user.type(raw, '14')
    expect(screen.getByText('1 unsaved change')).toBeInTheDocument()
    expect(screen.getAllByText('Changed').length).toBeGreaterThan(0)
    await user.click(screen.getByRole('button', { name: /review and save/i }))

    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByText('7')).toBeInTheDocument()
    expect(within(dialog).getByText('14')).toBeInTheDocument()
    expect(calls.some((call) => call.method === 'PUT')).toBe(false)
    await user.click(within(dialog).getByRole('button', { name: /save settings/i }))

    expect(await screen.findByText(/Retention applied to spans, trace_index/)).toBeInTheDocument()
    const write = calls.find((call) => call.method === 'PUT')
    expect(write?.body).toMatchObject({ retention: { raw_days: 14 } })
  })

  it('names the data a shorter retention deletes, and sends nothing on cancel', async () => {
    stub([{ match: '/admin/settings', method: 'GET', body: { settings } }])
    const user = userEvent.setup()
    renderPage(<Settings />)

    const raw = await screen.findByLabelText('Raw span retention (days)')
    await user.clear(raw)
    await user.type(raw, '3')
    await user.click(screen.getByRole('button', { name: /review and save/i }))

    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByText(/traces older than 3 days/i)).toBeInTheDocument()
    expect(within(dialog).getByRole('button', { name: /delete and save/i })).toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: /cancel/i }))
    expect(calls.some((call) => call.method === 'PUT')).toBe(false)
  })

  it('offers a changed value back to its default, and discards everything at once', async () => {
    stub([{ match: '/admin/settings', method: 'GET', body: { settings: { ...settings, instance_name: 'Acme' }, defaults: settings } }])
    const user = userEvent.setup()
    renderPage(<Settings />)

    const name = await screen.findByRole('textbox', { name: 'Instance name' })
    await user.click(screen.getByRole('button', { name: 'Reset Instance name to its default' }))
    expect(name).toHaveValue('SIRIUS')
    expect(screen.getByText('1 unsaved change')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: /discard/i }))
    expect(name).toHaveValue('Acme')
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

    const raw = await screen.findByLabelText('Rollup retention (days)')
    await user.clear(raw)
    await user.type(raw, '60')
    await user.click(screen.getByRole('button', { name: /review and save/i }))
    await user.click(within(await screen.findByRole('dialog')).getByRole('button', { name: /save settings/i }))
    expect(await screen.findByText('storage refused the new retention')).toBeInTheDocument()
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

    // The fields are read-only until the principal is known to hold the write.
    await screen.findByRole('button', { name: 'Retire' })
    const owner = screen.getByLabelText('Owner of checkout')
    await user.type(owner, 'Payments')
    await user.tab()

    await waitFor(() => {
      const write = calls.find((call) => call.method === 'PUT')
      expect(write?.body).toMatchObject({ team: 'Payments', environment: 'production' })
    })
  })

  it('writes nothing when a field is tabbed through unchanged', async () => {
    stub([{ match: '/registry', method: 'GET', body: { services: [entry] } }])

    const user = userEvent.setup()
    renderPage(<Registry />)

    await screen.findByRole('button', { name: 'Retire' })
    await user.click(screen.getByLabelText('Owner of checkout'))
    await user.tab()
    await user.tab()

    expect(calls.some((call) => call.method === 'PUT')).toBe(false)
  })

  it('leaves the fields read-only for somebody who may not write', async () => {
    stub([{ match: '/registry', method: 'GET', body: { services: [entry] } }], ['services:read'])
    renderPage(<Registry />)

    await waitFor(() => expect(calls.some((call) => call.url.includes('/auth/me'))).toBe(true))
    expect(await screen.findByLabelText('Owner of checkout')).toBeDisabled()
    expect(screen.queryByRole('button', { name: 'Retire' })).not.toBeInTheDocument()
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

  it('hides retired services until their tab is asked for, and counts both', async () => {
    const old = { ...retired, id: 2, service: 'legacy' }
    stub([{ match: '/registry', method: 'GET', body: { services: [entry, old] } }])

    const user = userEvent.setup()
    renderPage(<Registry />)

    expect(await screen.findByText('checkout')).toBeInTheDocument()
    expect(screen.queryByText('legacy')).not.toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Retired 1' }))

    expect(await screen.findByText('legacy')).toBeInTheDocument()
    expect(screen.queryByText('checkout')).not.toBeInTheDocument()
  })

  /* The list this was built for: a host's stray containers, in with the real
     services, where the one to remove had to be found by scrolling. */
  const estate = Array.from({ length: 60 }, (_, i) => ({
    ...entry,
    id: i + 1,
    service: `docker-${String(i + 1).padStart(2, '0')}`,
  }))

  it('finds a service by name, and pages what is left', async () => {
    stub([{ match: '/registry', method: 'GET', body: { services: estate } }])

    const user = userEvent.setup()
    renderPage(<Registry />)

    expect(await screen.findByText('docker-01')).toBeInTheDocument()
    expect(screen.queryByText('docker-26')).not.toBeInTheDocument()
    expect(screen.getByText('1–25 of 60')).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Page 2' }))
    expect(await screen.findByText('docker-26')).toBeInTheDocument()

    await user.type(screen.getByRole('searchbox'), 'docker-07')
    expect(await screen.findByText('docker-07')).toBeInTheDocument()
    expect(screen.queryByText('docker-26')).not.toBeInTheDocument()
    // One match is one page: the filter took the reader off page two.
    expect(screen.queryByText('1–25 of 60')).not.toBeInTheDocument()
  })

  it('says so when the filter matches nothing, not that there are no services', async () => {
    stub([{ match: '/registry', method: 'GET', body: { services: estate } }])

    const user = userEvent.setup()
    renderPage(<Registry />)

    await screen.findByText('docker-01')
    await user.type(screen.getByRole('searchbox'), 'nothing-called-this')

    expect(await screen.findByText('Nothing matches this filter.')).toBeInTheDocument()
  })

  it('narrows to the services filed under no application', async () => {
    const filed = { ...entry, id: 2, service: 'cart', namespace: 'shop' }
    const named = { ...entry, id: 3, service: 'billing', application: 'shop' }
    stub([{ match: '/registry', method: 'GET', body: { services: [entry, filed, named] } }])

    const user = userEvent.setup()
    renderPage(<Registry />)

    await screen.findByText('cart')
    await user.click(screen.getByRole('checkbox', { name: 'No application only' }))

    expect(await screen.findByText('checkout')).toBeInTheDocument()
    expect(screen.queryByText('cart')).not.toBeInTheDocument()
    expect(screen.queryByText('billing')).not.toBeInTheDocument()
  })

  it('retires everything the filter left, after asking', async () => {
    const mixed = [...estate.slice(0, 3), { ...entry, id: 99, service: 'checkout' }]
    stub([
      { match: '/registry', method: 'GET', body: { services: mixed } },
      { match: '/registry/', method: 'DELETE', body: retired },
    ])

    const user = userEvent.setup()
    renderPage(<Registry />)

    await screen.findAllByRole('button', { name: 'Retire' })
    await user.type(screen.getByRole('searchbox'), 'docker')
    await user.click(await screen.findByRole('checkbox', { name: 'Select all 3 matching' }))
    await user.click(screen.getByRole('button', { name: 'Retire selected' }))

    const dialog = await screen.findByRole('dialog')
    expect(dialog).toHaveTextContent('Retire 3 services?')
    expect(calls.some((call) => call.method === 'DELETE')).toBe(false)
    await user.click(within(dialog).getByRole('button', { name: 'Retire selected' }))

    await waitFor(() => {
      const retiring = calls.filter((call) => call.method === 'DELETE').map((call) => call.url)
      expect(retiring).toHaveLength(3)
      // The service that did not match stays out of it.
      expect(retiring.some((url) => url.includes('checkout'))).toBe(false)
    })
  })

  it('does not act on a service the filter has since hidden', async () => {
    const mixed = [...estate.slice(0, 2), { ...entry, id: 99, service: 'checkout' }]
    stub([{ match: '/registry', method: 'GET', body: { services: mixed } }])

    const user = userEvent.setup()
    renderPage(<Registry />)

    await user.click(await screen.findByRole('checkbox', { name: 'Select checkout' }))
    expect(screen.getByText('1 selected')).toBeInTheDocument()

    await user.type(screen.getByRole('searchbox'), 'docker')

    await waitFor(() => expect(screen.queryByText('1 selected')).not.toBeInTheDocument())
    expect(screen.queryByRole('button', { name: 'Retire selected' })).not.toBeInTheDocument()
  })

  it('offers no purge without the permission for it', async () => {
    stub([{ match: '/registry', method: 'GET', body: { services: [retired] } }], BASE_PERMISSIONS)
    const user = userEvent.setup()
    renderPage(<Registry />)

    await user.click(await screen.findByRole('button', { name: 'Retired 1' }))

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

    await user.click(await screen.findByRole('button', { name: 'Retired 1' }))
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
    const user = userEvent.setup()
    renderPage(<Registry />)

    await user.click(await screen.findByRole('button', { name: 'Retired 1' }))
    expect(await screen.findByText('still sending')).toBeInTheDocument()
  })
})

describe('teams', () => {
  const services = Array.from({ length: 20 }, (_, i) => ({ name: `svc-${String(i + 1).padStart(2, '0')}` }))

  it('narrows the service chips by name, so a large estate is not a wall of checkboxes', async () => {
    stub([
      { match: '/admin/teams', body: { teams: [{ id: 1, name: 'shop', slug: 'shop', members: [], services: [] }] } },
      { match: '/admin/users', body: { users: [] } },
      { match: '/services', body: { services } },
    ])

    const user = userEvent.setup()
    renderPage(<Teams />)

    expect(await screen.findByLabelText('svc-20 visible to shop')).toBeInTheDocument()
    await user.type(screen.getByRole('searchbox'), 'svc-07')

    await waitFor(() => expect(screen.queryByLabelText('svc-20 visible to shop')).not.toBeInTheDocument())
    expect(screen.getByLabelText('svc-07 visible to shop')).toBeInTheDocument()
  })

  it('does not say there are no teams while it is still asking', async () => {
    stub([{ match: '/admin/teams', status: 500, body: { error: { code: 'internal', message: 'no store' } } }])
    renderPage(<Teams />)

    expect(await screen.findByRole('alert')).toBeInTheDocument()
    expect(screen.queryByText(/No teams yet/)).not.toBeInTheDocument()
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

    const user = userEvent.setup()
    await user.click(await screen.findByRole('button', { name: 'Add user' }))
    const sheet = await screen.findByRole('dialog', { name: 'Add user' })

    expect(within(sheet).getByLabelText('Email')).toHaveAttribute('type', 'email')
    expect(within(sheet).getByLabelText('Display name')).toBeInTheDocument()
    expect(within(sheet).getByRole('group', { name: 'Role' })).toBeInTheDocument()
    expect(within(sheet).getByRole('radio', { name: /Viewer/ })).toBeChecked()
    expect(within(sheet).getByLabelText('Password')).toHaveAttribute('type', 'password')
  })

  /*
   * AdminLayout already prints the page's one h1 ("Administration"). Users
   * printed a second, so a screen reader's heading list showed two top-level
   * headings on /admin/users and on no other admin page (prod audit, 2026-11-27).
   */
  it('leaves the h1 to the admin layout', async () => {
    stub([{ match: '/admin/users', body: { users: [] } }])
    renderPage(<Users />)

    expect(await screen.findByRole('button', { name: /Add/ })).toBeInTheDocument()
    expect(screen.queryByRole('heading', { level: 1 })).not.toBeInTheDocument()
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

  it('narrows by state, selects many, and disables them with an undo', async () => {
    const user = userEvent.setup()
    stub([
      {
        match: '/admin/users',
        method: 'GET',
        body: {
          users: [
            { id: 1, email: 'admin@example.com', display_name: 'admin', role: 'admin', is_active: true, scope_mode: 'all', last_login_at: new Date().toISOString() },
            { id: 2, email: 'old@example.com', display_name: 'Old Timer', role: 'viewer', is_active: true, scope_mode: 'all', last_login_at: '2025-01-01T00:00:00Z' },
            { id: 3, email: 'new@example.com', display_name: '', role: 'viewer', is_active: true, scope_mode: 'all' },
          ],
        },
      },
      { match: '/admin/users/', method: 'PATCH', body: {} },
    ])
    renderPage(
      <ToastProvider>
        <Users />
      </ToastProvider>,
    )

    await user.click(await screen.findByRole('button', { name: 'Quiet 90+ days' }))
    expect(screen.getByText('Old Timer')).toBeInTheDocument()
    expect(screen.queryByText('new@example.com')).not.toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Any state' }))
    // One's own row cannot be chosen: the API refuses disabling yourself.
    expect(screen.getByRole('checkbox', { name: 'Select admin@example.com' })).toBeDisabled()
    await user.click(screen.getByRole('checkbox', { name: 'Select every person on this page' }))
    expect(screen.getByText('Selected: 2')).toBeInTheDocument()

    const bar = screen.getByRole('region', { name: 'Selected people' })
    await user.click(within(bar).getByRole('button', { name: 'Disable' }))
    await waitFor(() => expect(calls.filter((call) => call.method === 'PATCH')).toHaveLength(2))
    expect(calls.filter((call) => call.method === 'PATCH').map((call) => call.body)).toEqual([{ is_active: false }, { is_active: false }])

    await user.click(await screen.findByRole('button', { name: 'Undo' }))
    await waitFor(() => expect(calls.filter((call) => call.method === 'PATCH')).toHaveLength(4))
    expect(calls.filter((call) => call.method === 'PATCH').at(-1)?.body).toEqual({ is_active: true })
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

describe('the control page', () => {
  it('heads each screen with its own name, and offers the screens as one picker for a phone', async () => {
    stub([], [...BASE_PERMISSIONS])
    render(
      <MemoryRouter initialEntries={['/admin/users']}>
        <ConfirmProvider>
          <AuthProvider>
            <Routes>
              <Route path="/admin" element={<AdminLayout />}>
                <Route path="users" element={<p>list</p>} />
              </Route>
            </Routes>
          </AuthProvider>
        </ConfirmProvider>
      </MemoryRouter>,
    )
    expect(await screen.findByRole('heading', { level: 2, name: 'Users' })).toBeInTheDocument()
    expect(screen.getByRole('combobox', { name: 'Administration' })).toHaveTextContent('Users')
  })

  // The address of a screen with no link to it opened the screen, its buttons
  // included, around the API's refusal.
  it('does not open a screen the account may not read', async () => {
    stub([], ['services:read', 'teams:read'])
    render(
      <MemoryRouter initialEntries={['/admin/users']}>
        <ConfirmProvider>
          <AuthProvider>
            <Routes>
              <Route path="/admin" element={<AdminLayout />}>
                <Route path="users" element={<p>list</p>} />
              </Route>
            </Routes>
          </AuthProvider>
        </ConfirmProvider>
      </MemoryRouter>,
    )
    expect(await screen.findByText('This account has no access to this section')).toBeInTheDocument()
    expect(screen.queryByText('list')).not.toBeInTheDocument()
  })

  it('shows the teams to somebody who may only read them, with nothing to change', async () => {
    const team = { id: 3, name: 'Payments', slug: 'payments', members: [{ user_id: 9, email: 'lead@example.com' }], services: [] }
    stub([{ match: '/admin/teams', body: { teams: [team] } }, { match: '/services', body: { services: [] } }], ['services:read', 'teams:read'])
    renderPage(<Teams />)

    expect(await screen.findByText('lead@example.com')).toBeInTheDocument()
    expect(screen.getByText(/You can read this page/)).toBeInTheDocument()
    expect(screen.getByRole('checkbox', { name: /lead@example.com/ })).toBeDisabled()
    expect(screen.queryByRole('button', { name: 'Delete' })).not.toBeInTheDocument()
    expect(calls.some((call) => call.url.includes('/admin/users'))).toBe(false)
  })

  it('puts what wants attention on the sidebar, makes every number a way in, and lists the setup left', async () => {
    stub(
      [
        { match: '/admin/users', body: { users: [{ id: 1, email: 'a@example.com', role: 'owner', is_active: true, last_login_at: '2026-12-01T00:00:00Z' }] } },
        { match: '/admin/invitations', body: { invitations: [{ id: 1, status: 'pending' }, { id: 2, status: 'expired' }] } },
        { match: '/channels', body: { channels: [] } },
        { match: '/admin/settings', body: { settings: { otlp_http_endpoint: 'https://h:4318', otlp_grpc_endpoint: '', retention: { raw_days: 7, rollup_days: 30 } } } },
        { match: '/system', body: { ready: [{ name: 'clickhouse', ok: true, latency_ms: 1 }], workers: [], api: { routes: [] } } },
      ],
      [...BASE_PERMISSIONS, 'channels:read'],
    )
    render(
      <MemoryRouter initialEntries={['/admin']}>
        <ConfirmProvider>
          <AuthProvider>
            <Routes>
              <Route path="/admin" element={<AdminLayout />}>
                <Route index element={<AdminHome />} />
              </Route>
            </Routes>
          </AuthProvider>
        </ConfirmProvider>
      </MemoryRouter>,
    )

    // Two invitations want a look, one of them a problem.
    const badge = await screen.findByLabelText('Needs attention: 2')
    expect(badge.closest('a')).toHaveAttribute('href', '/admin/invitations')
    expect(badge).toHaveClass('admin-tab-badge-warn')

    expect(screen.getByRole('link', { name: /People/ })).toHaveAttribute('href', '/admin/users')
    expect(screen.getByText('Expired invitations: 1').closest('li')).toHaveClass('attention-warn')
    expect(screen.getByText('Setting up this instance')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Connect a notification channel' })).toHaveAttribute('href', '/admin/channels')
    expect(screen.getByText('Storage and control plane answer')).toBeInTheDocument()
  })
})

describe('API keys', () => {
  it('rotates a key with its own settings, shows the new one once, and offers to revoke the old', async () => {
    const old = { id: 7, name: 'collector', prefix: 'hk_old', scopes: ['ingest'], service: 'shop', created_by: 1, created_at: '2026-12-01T00:00:00Z', expires_at: '2027-03-01T00:00:00Z', quota_rps: 50 }
    stub(
      [
        { match: '/admin/api-keys', method: 'GET', body: { api_keys: [old] } },
        { match: '/admin/api-keys', method: 'POST', body: { api_key: { ...old, id: 8, prefix: 'hk_new' }, key_shown_once: 'hk_new_secret' } },
        { match: '/admin/api-keys/7', method: 'DELETE', body: {} },
      ],
      [...BASE_PERMISSIONS, 'apikeys:read', 'apikeys:write'],
    )
    const user = userEvent.setup()
    renderPage(<ApiKeys />)

    await user.click(await screen.findByRole('button', { name: 'Rotate' }))
    await user.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Rotate' }))

    expect(await screen.findByText('hk_new_secret')).toBeInTheDocument()
    const sent = calls.find((call) => call.method === 'POST')?.body as Record<string, unknown>
    expect(sent).toMatchObject({ name: 'collector', scopes: ['ingest'], service: 'shop', quota_rps: 50 })
    expect(typeof sent.expires_at).toBe('string')
    expect(calls.some((call) => call.method === 'DELETE')).toBe(false)

    await user.click(screen.getByRole('button', { name: 'Revoke the old key' }))
    await user.click(within(await screen.findByRole('dialog')).getByRole('button', { name: /revoke/i }))
    await waitFor(() => expect(calls.some((call) => call.method === 'DELETE' && call.url.endsWith('/admin/api-keys/7'))).toBe(true))
  })
})

describe('audit', () => {
  it('asks the server for the kind and period, groups by day and names each change', async () => {
    stub(
      [
        {
          match: '/admin/audit',
          body: {
            entries: [
              { actor: 'ada', action: 'DELETE /api/v1/admin/teams/{id}', status_code: 204, occurred_at: '2026-12-13T10:00:00Z', ip: '10.0.0.1' },
              { actor: 'bob', action: 'POST /api/v1/auth/login', status_code: 401, occurred_at: '2026-12-12T10:00:00Z' },
            ],
          },
        },
      ],
      [...BASE_PERMISSIONS, 'audit:read'],
    )
    const user = userEvent.setup()
    renderPage(<Audit />)

    expect(await screen.findByText('/admin/teams/{id}')).toBeInTheDocument()
    expect(screen.getAllByRole('rowheader').length).toBeGreaterThanOrEqual(1)
    expect(calls.find((call) => call.url.includes('/admin/audit'))?.url).toContain('from=')

    await user.click(screen.getByRole('button', { name: 'Refused only' }))
    await waitFor(() => expect(calls.some((call) => call.url.includes('failed=true'))).toBe(true))
    await user.click(screen.getByRole('button', { name: 'Deleted' }))
    await waitFor(() => expect(calls.some((call) => call.url.includes('action=DELETE'))).toBe(true))
  })
})
