import { afterEach, describe, expect, it, vi } from 'vitest'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router'

import { I18nProvider } from '../i18n/I18nProvider'
import { SavedViews } from './SavedViews'

/*
 * Saved views, through what makes them useful: they save the question the URL
 * is already asking, and applying one puts that question back in the URL
 * rather than in a component's state.
 */

function jsonResponse(status: number, body: unknown): Response {
  return { ok: status < 400, status, statusText: String(status), json: async () => body } as Response
}

let calls: { url: string; method: string; body: unknown }[]

function stub(views: unknown[], status = 200) {
  calls = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      const method = init?.method ?? 'GET'
      calls.push({ url, method, body: init?.body ? JSON.parse(String(init.body)) : undefined })
      if (method === 'POST') return jsonResponse(201, { id: 9, name: 'mine', route: '/logs', query: 'level=error' })
      if (method === 'DELETE') return jsonResponse(204, {})
      return jsonResponse(status, { views })
    }),
  )
}

function Here() {
  const { pathname, search } = useLocation()
  return <p data-testid="here">{pathname + search}</p>
}

function renderAt(path: string) {
  return render(
    <MemoryRouter initialEntries={[path]}>
      <I18nProvider initial="en">
        <SavedViews />
        <Routes>
          <Route path="*" element={<Here />} />
        </Routes>
      </I18nProvider>
    </MemoryRouter>,
  )
}

afterEach(() => vi.unstubAllGlobals())

describe('SavedViews', () => {
  it('saves the page’s current query string under a name', async () => {
    stub([])
    renderAt('/logs?level=error&service=payments')

    await userEvent.click(await screen.findByRole('button', { name: 'Saved views' }))
    await userEvent.type(screen.getByLabelText('Name'), 'payment errors')
    await userEvent.click(screen.getByRole('button', { name: 'Save this view' }))

    await waitFor(() => {
      const post = calls.find((call) => call.method === 'POST')
      expect(post?.body).toEqual({
        name: 'payment errors',
        route: '/logs',
        query: 'level=error&service=payments',
      })
    })
  })

  it('applies a view by navigating, so it survives a reload and can be shared', async () => {
    stub([
      { id: 1, name: 'payment errors', route: '/logs', query: 'level=error', created_at: '', updated_at: '' },
    ])
    renderAt('/logs')

    await userEvent.click(await screen.findByRole('button', { name: /Saved views/ }))
    await userEvent.click(await screen.findByRole('button', { name: 'payment errors' }))

    expect(screen.getByTestId('here')).toHaveTextContent('/logs?level=error')
  })

  it('asks only for the views of the page it is on', async () => {
    stub([])
    renderAt('/traces?service=checkout')
    await waitFor(() => expect(calls[0]?.url).toContain('route=%2Ftraces'))
  })

  it('is not offered on a page with nothing to filter', async () => {
    stub([])
    const { container } = renderAt('/glossary')
    await waitFor(() => expect(container.querySelector('.views')).toBeNull())
    expect(calls).toHaveLength(0)
  })
  /*
   * The panel is a popup over the page, and the three things that makes it owe
   * the operator: a way out that is not "find the button again", a close when
   * they go somewhere else, and a name on every control inside it.
   */

  it('closes when something outside it is clicked', async () => {
    stub([])
    renderAt('/logs')

    await userEvent.click(await screen.findByRole('button', { name: 'Saved views' }))
    expect(screen.getByLabelText('Name')).toBeInTheDocument()

    await userEvent.click(screen.getByTestId('here'))
    expect(screen.queryByLabelText('Name')).toBeNull()
  })

  it('closes on Escape and hands focus back to the button that opened it', async () => {
    stub([])
    renderAt('/logs')

    const trigger = await screen.findByRole('button', { name: 'Saved views' })
    await userEvent.click(trigger)
    await userEvent.type(screen.getByLabelText('Name'), 'x')
    await userEvent.keyboard('{Escape}')

    expect(screen.queryByLabelText('Name')).toBeNull()
    expect(trigger).toHaveFocus()
  })

  it('says which view each delete button deletes', async () => {
    stub([
      { id: 1, name: 'payment errors', route: '/logs', query: 'level=error', created_at: '', updated_at: '' },
      { id: 2, name: 'checkout latency', route: '/logs', query: 'level=warn', created_at: '', updated_at: '' },
    ])
    renderAt('/logs')

    await userEvent.click(await screen.findByRole('button', { name: /Saved views/ }))
    // Two buttons both named "Delete" are two identical rows to anybody who
    // cannot see which one they sit next to.
    expect(await screen.findByRole('button', { name: 'Delete payment errors' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Delete checkout latency' })).toBeInTheDocument()
  })

  it('names the panel it opens, so the button is not a toggle onto nothing', async () => {
    stub([])
    renderAt('/logs')

    const trigger = await screen.findByRole('button', { name: 'Saved views' })
    expect(trigger).toHaveAttribute('aria-expanded', 'false')
    await userEvent.click(trigger)

    expect(trigger).toHaveAttribute('aria-expanded', 'true')
    const panel = screen.getByRole('group', { name: 'Saved views' })
    expect(trigger).toHaveAttribute('aria-controls', panel.id)
  })

  it('does not send a second delete while the first is still in flight', async () => {
    stub([
      { id: 1, name: 'payment errors', route: '/logs', query: 'level=error', created_at: '', updated_at: '' },
    ])
    // A DELETE that never settles: the point is what the button does meanwhile.
    const slow = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const method = init?.method ?? 'GET'
      calls.push({ url: String(input), method, body: undefined })
      if (method === 'DELETE') return new Promise<Response>(() => {})
      return jsonResponse(200, {
        views: [{ id: 1, name: 'payment errors', route: '/logs', query: 'level=error', created_at: '', updated_at: '' }],
      })
    })
    vi.stubGlobal('fetch', slow)
    renderAt('/logs')

    await userEvent.click(await screen.findByRole('button', { name: /Saved views/ }))
    const remove = await screen.findByRole('button', { name: 'Delete payment errors' })
    await userEvent.click(remove)

    expect(remove).toBeDisabled()
    expect(calls.filter((call) => call.method === 'DELETE')).toHaveLength(1)
  })
})
