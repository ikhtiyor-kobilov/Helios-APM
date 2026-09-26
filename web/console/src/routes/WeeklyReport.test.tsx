import { afterEach, describe, expect, it, vi } from 'vitest'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'

import { AuthProvider } from '../auth/AuthProvider'
import { I18nProvider } from '../i18n/I18nProvider'
import { WeeklyReport } from './WeeklyReport'

let posted = 0

function stub(scheduled: boolean) {
  posted = 0
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      const json = (body: unknown) => ({ ok: true, status: 200, statusText: '200', json: async () => body })
      if (url.includes('/auth/me')) {
        return json({
          user: { id: 1, email: 'a@example.com', display_name: 'a', role: 'admin', kind: 'user' },
          permissions: ['settings:read', 'settings:write'],
          scope: { mode: 'all', services: [] },
          auth_enabled: true,
        })
      }
      if (url.includes('/reports/weekly/send') && init?.method === 'POST') {
        posted++
        return json({ sent: true })
      }
      return json({
        report: {
          from: '2026-09-21T09:00:00Z',
          to: '2026-09-28T09:00:00Z',
          services: 4,
          calls: 120000,
          worse: [{ service: 'checkout', why: 'failing 4.00% of calls, was 0.20%' }],
          incidents: { opened: 2, resolved: 1, still_open: 1, mttr_minutes: 30 },
          down: [],
        },
        text: 'Week of 21 Sep – 28 Sep 2026\n  • checkout — failing 4.00% of calls, was 0.20%',
        scheduled,
      })
    }),
  )
}

function renderPage() {
  return render(
    <MemoryRouter>
      <I18nProvider initial="en">
        <AuthProvider>
          <WeeklyReport />
        </AuthProvider>
      </I18nProvider>
    </MemoryRouter>,
  )
}

describe('WeeklyReport', () => {
  afterEach(() => vi.unstubAllGlobals())

  it('previews the exact message and sends it on request', async () => {
    stub(true)
    renderPage()
    expect(await screen.findByText(/checkout — failing 4.00%/)).toBeInTheDocument()
    await userEvent.click(await screen.findByRole('button', { name: 'Send now' }))
    await waitFor(() => expect(posted).toBe(1))
  })

  it('says how to schedule it when no channel is configured, and offers no send', async () => {
    stub(false)
    renderPage()
    expect(await screen.findByText(/HELIOS_REPORT_CHANNELS/)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Send now' })).toBeNull()
  })
})
