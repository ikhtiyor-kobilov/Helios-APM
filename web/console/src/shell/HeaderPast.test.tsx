import { afterEach, describe, expect, it, vi } from 'vitest'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router'

import { AuthProvider } from '../auth/AuthProvider'
import { I18nProvider } from '../i18n/I18nProvider'
import { QueryProvider } from '../state/query'
import { WhatsNewProvider } from '../whatsnew/WhatsNewProvider'
import { Header } from './Header'
import { contextSummary } from './TopBar'

/* A fixed window in the past must not look like now: the header says so and
   offers the way back, on the pages the window controls. */

function Here() {
  return <p data-testid="here">{useLocation().search}</p>
}

function renderAt(path: string, withControls = true) {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string) => {
      const body = String(url).includes('/auth/me')
        ? { user: { id: 1, email: 'sre@example.com', role: 'admin', kind: 'user' }, permissions: [], scope: { mode: 'all', services: [] }, auth_enabled: true }
        : { services: [] }
      return { ok: true, status: 200, statusText: '200', json: async () => body } as Response
    }),
  )
  return render(
    <MemoryRouter initialEntries={[path]}>
      <I18nProvider initial="en">
        <AuthProvider>
          <QueryProvider>
            <WhatsNewProvider>
              <Header menuOpen={false} onMenu={() => {}}>
                {withControls && <span>controls</span>}
              </Header>
              <Routes>
                <Route path="*" element={<Here />} />
              </Routes>
            </WhatsNewProvider>
          </QueryProvider>
        </AuthProvider>
      </I18nProvider>
    </MemoryRouter>,
  )
}

const PAST = '/?range=abs&from=2026-12-12T10%3A00%3A00.000Z&to=2026-12-12T11%3A00%3A00.000Z'

afterEach(() => vi.unstubAllGlobals())

describe('the header in a past window', () => {
  it('says the window is not live, and goes back to the nearest live one', async () => {
    renderAt(PAST)
    expect(screen.getByRole('banner')).toHaveClass('is-past')
    expect(screen.getByRole('status')).toHaveTextContent('Past window, not live')
    await userEvent.click(screen.getByRole('button', { name: 'Back to live' }))
    expect(screen.getByTestId('here')).toHaveTextContent('range=1h')
    expect(screen.getByRole('banner')).not.toHaveClass('is-past')
  })

  it('says nothing on a live window, or on a page the window does not control', () => {
    renderAt('/?range=1h')
    expect(screen.queryByRole('button', { name: 'Back to live' })).toBeNull()
  })

  it('says nothing on the console’s own pages', () => {
    renderAt(PAST, false)
    expect(screen.queryByRole('button', { name: 'Back to live' })).toBeNull()
  })
})

describe('contextSummary', () => {
  it('reads as one line, naming every environment when none is picked', () => {
    expect(contextSummary('', 'Last hour', '30s', 'All')).toBe('All · Last hour · 30s')
    expect(contextSummary('prod', 'Last hour', 'Off', 'All')).toBe('prod · Last hour · Off')
  })
})
