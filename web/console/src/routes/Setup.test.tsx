import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'

import { AuthProvider } from '../auth/AuthProvider'
import { Setup } from './Setup'

/*
 * The wizard, through the three things it promises: a key that exists, a
 * snippet carrying it, and a panel that names which of the usual causes applies
 * when nothing arrives.
 */

const targets = {
  targets: [
    {
      id: 'docker-compose',
      label: 'Docker Compose',
      kind: 'platform',
      summary: 'A collector sidecar in your Compose project.',
      auto_instrumented: true,
    },
    {
      id: 'go',
      label: 'Go',
      kind: 'language',
      summary: 'The OpenTelemetry Go SDK.',
      auto_instrumented: false,
    },
  ],
}

const instructions = {
  target: targets.targets[1],
  snippets: [
    {
      title: 'Environment',
      language: 'bash',
      body: 'export OTEL_EXPORTER_OTLP_HEADERS="Authorization=Bearer hlsk_0011aabb_secret"',
    },
  ],
  notes: ['The endpoint must be reachable from wherever the service runs.'],
}

function principal(permissions: string[]) {
  return {
    user: { id: 1, email: 'admin@example.com', display_name: 'admin', role: 'admin', kind: 'user' },
    permissions,
    scope: { mode: 'all', services: [] },
    auth_enabled: true,
  }
}

function jsonResponse(status: number, body: unknown): Response {
  return { ok: status < 400, status, statusText: String(status), json: async () => body } as Response
}

let calls: { url: string; method: string; body: unknown }[]

/** Routes each request by path, so a test states what the server holds rather
 *  than the order the component happens to ask in. */
function stub(handlers: Record<string, unknown>, permissions = ['apikeys:write', 'services:read']) {
  calls = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      calls.push({
        url,
        method: init?.method ?? 'GET',
        body: init?.body ? JSON.parse(String(init.body)) : undefined,
      })
      if (url.includes('/auth/me')) return jsonResponse(200, principal(permissions))
      for (const [fragment, body] of Object.entries(handlers)) {
        if (url.includes(fragment)) return jsonResponse(200, body)
      }
      return jsonResponse(404, { error: { code: 'not_found', message: url } })
    }),
  )
}

function renderSetup() {
  return render(
    <MemoryRouter>
      <AuthProvider>
        <Setup />
      </AuthProvider>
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

describe('quick setup', () => {
  it('mints an ingest key and shows a snippet that carries it', async () => {
    stub({
      '/setup/targets': targets,
      '/setup/keys': {
        api_key: { id: 1, name: 'quick setup: checkout', prefix: '0011aabb', scopes: ['ingest'], created_by: 1, created_at: '' },
        key_shown_once: 'hlsk_0011aabb_secret',
        key_prefix: '0011aabb',
        instructions,
      },
      '/setup/status': {
        state: 'waiting',
        service: 'checkout',
        headline: 'Nothing has arrived yet.',
        hint: 'Nothing has reached HELIOS on this key.',
        spans: 0,
      },
    })

    const user = userEvent.setup()
    renderSetup()

    await screen.findByText('Docker Compose')
    await user.type(screen.getByLabelText('Service name'), 'checkout')
    await user.click(screen.getByRole('button', { name: 'Go' }))

    // The plaintext appears on its own exactly once, and the page says so.
    expect(await screen.findByText('hlsk_0011aabb_secret')).toBeInTheDocument()
    expect(screen.getByText(/shown once/i)).toBeInTheDocument()

    // The snippet already carries the key: nothing has to be pasted into it.
    expect(await screen.findByText(/Authorization=Bearer hlsk_0011aabb_secret/)).toBeInTheDocument()

    const mint = calls.find((call) => call.url.includes('/setup/keys'))
    expect(mint?.method).toBe('POST')
    expect(mint?.body).toMatchObject({ service: 'checkout', target: 'go' })
  })

  // Picking the runtime is the commit, so switching runtimes must not mint a
  // second key for the same service.
  it('mints one key per service, however many runtimes are tried', async () => {
    stub({
      '/setup/targets': targets,
      '/setup/keys': {
        api_key: { id: 1, name: 'k', prefix: '0011aabb', scopes: ['ingest'], created_by: 1, created_at: '' },
        key_shown_once: 'hlsk_0011aabb_secret',
        key_prefix: '0011aabb',
        instructions,
      },
      '/setup/snippet': instructions,
      '/setup/status': { state: 'waiting', service: 'checkout', headline: 'Nothing has arrived yet.', spans: 0 },
    })

    const user = userEvent.setup()
    renderSetup()

    await screen.findByText('Go')
    await user.type(screen.getByLabelText('Service name'), 'checkout')
    await user.click(screen.getByRole('button', { name: 'Go' }))
    await screen.findByText('Nothing has arrived yet.')
    await user.click(screen.getByRole('button', { name: /Docker Compose/ }))

    await waitFor(() => {
      const snippet = calls.find((call) => call.url.includes('/setup/snippet'))
      expect(snippet?.body).toMatchObject({ target: 'docker-compose', api_key: 'hlsk_0011aabb_secret' })
    })
    expect(calls.filter((call) => call.url.includes('/setup/keys'))).toHaveLength(1)
  })

  it('keeps the runtimes shut until the service has a name', async () => {
    stub({ '/setup/targets': targets })
    renderSetup()
    expect(await screen.findByRole('button', { name: 'Go' })).toBeDisabled()
    expect(screen.getByText(/name the service first/i)).toBeInTheDocument()
  })

  it('names the cause when the collector is refusing the key', async () => {
    stub({
      '/setup/targets': targets,
      '/setup/keys': {
        api_key: { id: 1, name: 'k', prefix: '0011aabb', scopes: ['ingest'], created_by: 1, created_at: '' },
        key_shown_once: 'hlsk_0011aabb_secret',
        key_prefix: '0011aabb',
        instructions,
      },
      '/setup/status': {
        state: 'key_rejected',
        service: 'checkout',
        headline: 'Requests are arriving and the key is being refused.',
        hint: 'Check that the key was copied whole and that it carries the ingest scope.',
        detail: 'the key does not carry the ingest scope',
        spans: 0,
      },
    })

    const user = userEvent.setup()
    renderSetup()

    await screen.findByText('Go')
    await user.type(screen.getByLabelText('Service name'), 'checkout')
    await user.click(screen.getByRole('button', { name: 'Go' }))

    expect(
      await screen.findByText('Requests are arriving and the key is being refused.'),
    ).toBeInTheDocument()
    // The collector's own words, not just the category.
    expect(screen.getByText('the key does not carry the ingest scope')).toBeInTheDocument()
  })

  it('says a service is arriving under another name rather than showing silence', async () => {
    stub({
      '/setup/targets': targets,
      '/setup/keys': {
        api_key: { id: 1, name: 'k', prefix: '0011aabb', scopes: ['ingest'], created_by: 1, created_at: '' },
        key_shown_once: 'hlsk_0011aabb_secret',
        key_prefix: '0011aabb',
        instructions,
      },
      '/setup/status': {
        state: 'wrong_service',
        service: 'checkout',
        headline: 'Telemetry is arriving on this key under a different service name.',
        hint: 'Set OTEL_SERVICE_NAME to checkout.',
        other_services: ['unknown_service:node'],
        spans: 0,
      },
    })

    const user = userEvent.setup()
    renderSetup()

    await screen.findByText('Go')
    await user.type(screen.getByLabelText('Service name'), 'checkout')
    await user.click(screen.getByRole('button', { name: 'Go' }))

    expect(await screen.findByText(/Arriving as: unknown_service:node/)).toBeInTheDocument()
  })

  it('lets an account that cannot mint keys still read the instructions', async () => {
    stub(
      {
        '/setup/targets': targets,
        '/setup/snippet': instructions,
        '/setup/status': { state: 'waiting', service: 'checkout', headline: 'Nothing has arrived yet.', spans: 0 },
      },
      ['services:read'],
    )

    const user = userEvent.setup()
    renderSetup()

    await screen.findByText('Go')
    expect(screen.getByText(/cannot create keys/i)).toBeInTheDocument()

    await user.type(screen.getByLabelText('Service name'), 'checkout')
    await user.click(screen.getByRole('button', { name: 'Go' }))

    await waitFor(() =>
      expect(calls.some((call) => call.url.includes('/setup/snippet'))).toBe(true),
    )
    expect(calls.some((call) => call.url.includes('/setup/keys'))).toBe(false)
  })
})
