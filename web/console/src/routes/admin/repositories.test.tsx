import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'

import { AuthProvider } from '../../auth/AuthProvider'
import { Repositories } from './Repositories'

/*
 * The repositories screen, through the two things it is actually for:
 * connecting a repository without ever handling a credential, and running an
 * index whose result is worth reading.
 */

function jsonResponse(status: number, body: unknown): Response {
  return { ok: status < 400, status, statusText: String(status), json: async () => body } as Response
}

let calls: { url: string; method: string; body: unknown }[]

function stub(handlers: { match: string; method?: string; body: unknown; status?: number }[]) {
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
          permissions: ['services:read', 'services:write', 'telemetry:read'],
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

const REPO = {
  id: 1,
  name: 'orders',
  provider: 'github',
  url: 'https://github.com/acme/orders',
  project_identifier: 'acme/orders',
  default_branch: 'main',
  local_path: '/srv/repos/orders',
  services: ['orders-api'],
  indexing_status: 'ready',
  indexed_commit: 'abc123def456',
}

beforeEach(() => {
  document.cookie = 'helios_csrf=csrf-value'
})

afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

function renderPage() {
  return render(
    <MemoryRouter>
      <AuthProvider>
        <Repositories />
      </AuthProvider>
    </MemoryRouter>,
  )
}

describe('repositories', () => {
  it('never sends a credential, only the name of one', async () => {
    stub([
      { match: '/repositories', method: 'GET', body: { repositories: [] } },
      { match: '/repositories', method: 'POST', body: { ...REPO, id: 2, indexing_status: 'pending' } },
    ])
    renderPage()

    await screen.findByText(/No repository is connected yet/)
    // findBy, not getBy: the form is behind `can('services:write')`, so it
    // appears when /auth/me resolves — which is a different request from the
    // one that produced the empty-state text above. Under a loaded suite the
    // two settle in the other order and the form is not there yet.
    await userEvent.type(await screen.findByLabelText('Name'), 'orders')
    await userEvent.type(screen.getByLabelText('URL'), 'https://github.com/acme/orders')
    await userEvent.type(screen.getByLabelText('Local clone path'), '/srv/repos/orders')
    await userEvent.type(screen.getByLabelText('Services'), 'orders-api, orders-worker')
    await userEvent.type(screen.getByLabelText('Auth secret name'), 'HELIOS_REPO_TOKEN_ORDERS')
    await userEvent.click(screen.getByRole('button', { name: 'Connect' }))

    const post = await waitFor(() => {
      const found = calls.find((call) => call.method === 'POST')
      expect(found).toBeDefined()
      return found!
    })
    const body = post.body as Record<string, unknown>
    expect(body.auth_secret_ref).toBe('HELIOS_REPO_TOKEN_ORDERS')
    // The services field is a list to the API, however it is typed here.
    expect(body.services).toEqual(['orders-api', 'orders-worker'])
    // Nothing that could be a token has a home in this payload.
    expect(Object.keys(body)).not.toContain('token')
    expect(Object.keys(body)).not.toContain('password')
  })

  it('reports what an index run actually did', async () => {
    stub([
      { match: '/repositories/1/index', method: 'POST', body: {
        commit: 'ffee0099aabbccdd', mode: 'incremental',
        files_indexed: 42, files_skipped: 3, symbols: 1900, findings: 7,
      } },
      { match: '/repositories', method: 'GET', body: { repositories: [REPO] } },
    ])
    renderPage()

    await screen.findByText('orders')
    await userEvent.click(screen.getByRole('button', { name: 'Index' }))

    expect(await screen.findByText(/1.9k symbols/)).toBeInTheDocument()
    expect(screen.getByText(/ffee0099/)).toBeInTheDocument()
  })

  it('follows a queued run instead of holding the button open', async () => {
    // The run is queued, and the list that comes back shows it running: the
    // screen has to report the queue rather than an empty summary.
    stub([
      { match: '/repositories/1/index', method: 'POST', status: 202, body: {
        status: 'queued', repository_id: 1,
      } },
      { match: '/repositories', method: 'GET', body: {
        repositories: [{ ...REPO, indexing_status: 'indexing' }],
      } },
    ])
    renderPage()

    await screen.findByText('orders')
    await userEvent.click(screen.getByRole('button', { name: 'Index' }))

    expect(await screen.findByText(/indexing queued/)).toBeInTheDocument()
    // Queued asynchronously: the request must carry the flag, or the server
    // would parse the repository on the request thread as before.
    const post = calls.find((call) => call.method === 'POST')
    expect(post?.url).toContain('async=true')
  })

  it('says a repository has never been indexed rather than showing nothing', async () => {
    stub([
      { match: '/repositories', method: 'GET', body: {
        repositories: [{ ...REPO, indexing_status: 'pending', indexed_commit: '' }],
      } },
    ])
    renderPage()

    expect(await screen.findByText(/never indexed/)).toBeInTheDocument()
  })
})
