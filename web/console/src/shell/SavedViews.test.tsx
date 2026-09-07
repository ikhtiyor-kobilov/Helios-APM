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
})
