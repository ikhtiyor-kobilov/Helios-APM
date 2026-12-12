import { afterEach, describe, expect, it, vi } from 'vitest'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'

import { AuthProvider } from '../auth/AuthProvider'
import { I18nProvider } from '../i18n/I18nProvider'
import type { ServiceSummary } from '../lib/api'
import { StarButton } from './StarButton'
import { WatchlistPanel } from './WatchlistPanel'
import { WatchlistProvider } from './WatchlistProvider'

/*
 * A star clicked on a service page puts the service on the home page, and the
 * save keeps every other preference the account had.
 */

function jsonResponse(status: number, body: unknown): Response {
  return { ok: status < 400, status, statusText: String(status), json: async () => body } as Response
}

let puts: unknown[]

function stub(stored: Record<string, unknown>) {
  puts = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      if (url.includes('/auth/me')) {
        return jsonResponse(200, {
          user: { id: 1, email: 'ada@example.com', display_name: 'Ada', role: 'editor', kind: 'user' },
          permissions: [],
          scope: { mode: 'all', services: [] },
          auth_enabled: true,
        })
      }
      if (url.includes('/auth/preferences')) {
        if (init?.method === 'PUT') {
          const body = JSON.parse(String(init.body))
          puts.push(body)
          return jsonResponse(200, body)
        }
        return jsonResponse(200, stored)
      }
      return jsonResponse(404, {})
    }),
  )
}

afterEach(() => {
  vi.unstubAllGlobals()
  window.localStorage.clear()
})

const orders: ServiceSummary = {
  name: 'orders',
  environments: null,
  versions: null,
  last_seen: '2026-12-12T00:00:00Z',
  calls: 600,
  errors: 6,
  error_rate: 0.01,
  calls_per_sec: 10,
  latency: { p50_ns: 1e6, p95_ns: 42e6, p99_ns: 9e7 },
}

function renderBoth() {
  return render(
    <MemoryRouter>
      <I18nProvider initial="en">
        <AuthProvider>
          <WatchlistProvider>
            <StarButton name="orders" />
            <WatchlistPanel services={[orders]} trends={null} />
          </WatchlistProvider>
        </AuthProvider>
      </I18nProvider>
    </MemoryRouter>,
  )
}

describe('the watchlist', () => {
  it('draws nothing until something is starred, then the starred service with its numbers', async () => {
    stub({ language: 'uz' })
    renderBoth()
    const star = await screen.findByRole('button', { name: 'Watch orders' })
    expect(star).toHaveAttribute('aria-pressed', 'false')
    expect(screen.queryByRole('heading', { name: 'Watching' })).not.toBeInTheDocument()

    await userEvent.click(star)

    expect(screen.getByRole('heading', { name: 'Watching' })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'orders' })).toHaveAttribute('href', '/services/orders')
    expect(screen.getByText('1.0%')).toBeInTheDocument()
    expect(screen.getAllByRole('button', { name: 'Watch orders' })[0]).toHaveAttribute('aria-pressed', 'true')
    // Saved on the account with the language it already had.
    await waitFor(() => expect(puts).toEqual([{ language: 'uz', watchlist: ['orders'] }]))
  })

  it('opens with what the account starred', async () => {
    stub({ watchlist: ['orders'] })
    renderBoth()
    expect(await screen.findByRole('heading', { name: 'Watching' })).toBeInTheDocument()
  })
})
