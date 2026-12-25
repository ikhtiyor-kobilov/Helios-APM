import { afterEach, describe, expect, it, vi } from 'vitest'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router'

import { catalogs } from '../i18n/catalogs'
import { I18nProvider } from '../i18n/I18nProvider'
import { AuthProvider } from '../auth/AuthProvider'
import { WhatsNew } from '../routes/WhatsNew'
import { WHATS_NEW } from './entries'
import { WhatsNewCard } from './WhatsNewCard'
import { useWhatsNew, WhatsNewProvider } from './WhatsNewProvider'

/*
 * The news, through what makes it worth having: told once, to the person who
 * can use it, and never the whole history to somebody who just arrived.
 */

const NEWEST = WHATS_NEW[0]!.id
// These readers hold no permission, so they are told only about entries that
// need none: the newest of those, and the newest headline among them.
const NEWEST_OPEN = WHATS_NEW.find((entry) => !entry.requires)!.id
const HEADLINE = WHATS_NEW.find((entry) => entry.highlight && !entry.requires)!

function jsonResponse(status: number, body: unknown): Response {
  return { ok: status < 400, status, statusText: String(status), json: async () => body } as Response
}

let marks: number[]

function stub({
  seen,
  permissions = [],
  kind = 'user',
  failSeen = false,
}: {
  seen: number | null
  permissions?: string[]
  kind?: 'user' | 'api_key'
  failSeen?: boolean
}) {
  marks = []
  const calls: string[] = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      calls.push(url)
      if (url.endsWith('/auth/me')) {
        return jsonResponse(200, {
          user: { id: 7, email: 'a@b.c', display_name: 'A', role: 'viewer', kind },
          permissions,
          scope: { mode: 'all', services: [] },
          auth_enabled: true,
        })
      }
      if (init?.method === 'POST') {
        marks.push((JSON.parse(String(init.body)) as { seen: number }).seen)
        return jsonResponse(204, {})
      }
      return failSeen ? jsonResponse(500, {}) : jsonResponse(200, { seen })
    }),
  )
  return calls
}

function Unread() {
  const { unseen } = useWhatsNew()
  return <p data-testid="unread">{unseen.length}</p>
}

function Here() {
  return <p data-testid="here">{useLocation().pathname}</p>
}

function renderConsole(path = '/services') {
  return render(
    <MemoryRouter initialEntries={[path]}>
      <I18nProvider initial="en">
        <AuthProvider>
          <WhatsNewProvider>
            <Unread />
            <WhatsNewCard />
            <Here />
            <Routes>
              <Route path="/whats-new" element={<WhatsNew />} />
              <Route path="*" element={null} />
            </Routes>
          </WhatsNewProvider>
        </AuthProvider>
      </I18nProvider>
    </MemoryRouter>,
  )
}

const unread = () => screen.getByTestId('unread').textContent

afterEach(() => vi.unstubAllGlobals())

describe('the entries', () => {
  it('run newest first, each id once, each day never earlier than the next', () => {
    for (let i = 1; i < WHATS_NEW.length; i += 1) {
      expect(WHATS_NEW[i]!.id).toBeLessThan(WHATS_NEW[i - 1]!.id)
      expect(WHATS_NEW[i]!.date <= WHATS_NEW[i - 1]!.date).toBe(true)
    }
  })

  it('all say something, in every language', () => {
    for (const locale of ['en', 'uz', 'ru'] as const) {
      const catalog = catalogs[locale]!
      for (const entry of WHATS_NEW) {
        expect(catalog[`whatsnew.entry.${entry.slug}.title`], `${locale} ${entry.slug}`).toBeTruthy()
        expect(catalog[`whatsnew.entry.${entry.slug}.body`], `${locale} ${entry.slug}`).toBeTruthy()
      }
    }
  })
})

describe('the card', () => {
  it('tells the headline once to somebody who has not seen it', async () => {
    stub({ seen: HEADLINE.id - 1 })
    renderConsole()

    expect(await screen.findByRole('status', { name: 'What’s new' })).toBeInTheDocument()
    expect(screen.getByRole('heading', { name: catalogs.en![`whatsnew.entry.${HEADLINE.slug}.title`] })).toBeInTheDocument()

    await userEvent.click(screen.getByRole('button', { name: 'Dismiss' }))

    expect(screen.queryByRole('status', { name: 'What’s new' })).not.toBeInTheDocument()
    expect(unread()).toBe('0')
    expect(marks).toEqual([NEWEST])
  })

  it('stays away from somebody who has seen everything', async () => {
    const calls = stub({ seen: NEWEST })
    renderConsole()
    await waitFor(() => expect(calls.filter((url) => url.endsWith('/auth/whats-new'))).toHaveLength(1))

    expect(screen.queryByRole('status', { name: 'What’s new' })).not.toBeInTheDocument()
    expect(marks).toEqual([])
  })

  it('tells a new colleague nothing, and records that it did not', async () => {
    stub({ seen: null })
    renderConsole()
    await waitFor(() => expect(marks).toEqual([NEWEST]))

    expect(screen.queryByRole('status', { name: 'What’s new' })).not.toBeInTheDocument()
    expect(unread()).toBe('0')
  })

  it('says nothing when the mark cannot be read', async () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    const calls = stub({ seen: 0, failSeen: true })
    renderConsole()
    await waitFor(() => expect(calls.filter((url) => url.endsWith('/auth/whats-new'))).toHaveLength(1))
    await waitFor(() => expect(warn).toHaveBeenCalled())
    warn.mockRestore()

    expect(screen.queryByRole('status', { name: 'What’s new' })).not.toBeInTheDocument()
    expect(marks).toEqual([])
  })

  it('asks nothing for an API key, which has nowhere to keep a mark', async () => {
    const calls = stub({ seen: 0, kind: 'api_key' })
    renderConsole()
    await waitFor(() => expect(calls.some((url) => url.endsWith('/auth/me'))).toBe(true))
    await new Promise((resolve) => setTimeout(resolve, 20))

    expect(calls.some((url) => url.endsWith('/auth/whats-new'))).toBe(false)
  })

  it('counts what else is unread beside the headline', async () => {
    // Unread: the headline, the open entry before it and any after it. An entry this reader
    // lacks the permission for is not news to them and is not counted.
    const before = WHATS_NEW.find((entry) => !entry.requires && entry.id < HEADLINE.id)!
    stub({ seen: before.id - 1 })
    renderConsole()

    expect(await screen.findByRole('status', { name: 'What’s new' })).toBeInTheDocument()
    const more = WHATS_NEW.filter((entry) => !entry.requires && entry.id >= before.id).length - 1
    expect(screen.getByText(more === 1 ? '1 more update' : `${more} more updates`)).toBeInTheDocument()
  })

  it('does not interrupt for an unread entry that is not a headline', async () => {
    // Read up to the headline, so nothing unread is worth a card. The bell
    // still has it: this is what the list is for.
    vi.resetModules()
    vi.doMock('./entries', () => ({
      WHATS_NEW: [{ id: 2, slug: 'filterTyping', date: '2026-11-05', kind: 'fix' }],
    }))
    const { WhatsNewProvider: Provider, useWhatsNew: read } = await import('./WhatsNewProvider')
    const { WhatsNewCard: Card } = await import('./WhatsNewCard')
    const { AuthProvider: Auth } = await import('../auth/AuthProvider')
    const { I18nProvider: I18n } = await import('../i18n/I18nProvider')
    vi.doUnmock('./entries')

    function Count() {
      return <p data-testid="count">{read().unseen.length}</p>
    }
    stub({ seen: 1 })
    render(
      <MemoryRouter>
        <I18n initial="en">
          <Auth>
            <Provider>
              <Count />
              <Card />
            </Provider>
          </Auth>
        </I18n>
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByTestId('count').textContent).toBe('1'))
    expect(screen.queryByRole('status')).not.toBeInTheDocument()
  })
})

describe('the page', () => {
  it('puts the bell out by being opened, and keeps the marks for the visit', async () => {
    stub({ seen: NEWEST_OPEN - 1, permissions: [] })
    renderConsole('/whats-new')

    await waitFor(() => expect(marks).toEqual([NEWEST]))
    expect(unread()).toBe('0')
    // Only the entry that arrived since the last visit is marked as new.
    expect(screen.getAllByText('New')).toHaveLength(1)
  })

  it('names each day in words, without depending on the browser knowing the language', async () => {
    stub({ seen: NEWEST })
    renderConsole('/whats-new')

    expect(await screen.findByRole('heading', { name: 'November 5, 2026' })).toBeInTheDocument()
    expect(screen.getByRole('heading', { name: 'October 31, 2026' })).toBeInTheDocument()
  })

  it('leaves out news about what the reader cannot use', async () => {
    stub({ seen: NEWEST, permissions: [] })
    const { unmount } = renderConsole('/whats-new')
    expect(await screen.findByRole('heading', { name: 'See where a request spent its time' })).toBeInTheDocument()
    await waitFor(() => expect(screen.queryByRole('heading', { name: 'Find and clean up services' })).not.toBeInTheDocument())
    unmount()

    stub({ seen: NEWEST, permissions: ['services:write'] })
    renderConsole('/whats-new')
    expect(await screen.findByRole('heading', { name: 'Find and clean up services' })).toBeInTheDocument()
  })
})
