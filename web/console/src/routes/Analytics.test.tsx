import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router'

import { Analytics } from './Analytics'
import { I18nProvider } from '../i18n/I18nProvider'
import { QueryProvider } from '../state/query'

/*
 * The analytics query language from the console: write a query, run it, read
 * a table — and when it does not parse, see where.
 */

let posted: unknown[] = []

function stub(reply: { status: number; body: unknown }) {
  posted = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (_input: RequestInfo | URL, init?: RequestInit) => {
      posted.push(init?.body ? JSON.parse(String(init.body)) : undefined)
      return { ok: reply.status < 400, status: reply.status, statusText: '', json: async () => reply.body } as Response
    }),
  )
}

afterEach(() => vi.unstubAllGlobals())

function Here() {
  return <p data-testid="here">{useLocation().search}</p>
}

function show(path = '/analytics') {
  render(
    <MemoryRouter initialEntries={[path]}>
      <I18nProvider initial="en">
        <QueryProvider>
          <Routes>
            <Route path="/analytics" element={<><Analytics /><Here /></>} />
          </Routes>
        </QueryProvider>
      </I18nProvider>
    </MemoryRouter>,
  )
}

describe('the analytics page', () => {
  it('runs the query and draws the result, keeping the query in the URL', async () => {
    stub({
      status: 200,
      body: {
        range: { from: '', to: '' },
        result: {
          columns: [{ name: 'transaction', kind: 'text' }, { name: 'p95(duration)', kind: 'number' }],
          rows: [['POST /checkout/{id}', 412.5]],
          truncated: false,
        },
      },
    })
    show()
    const box = screen.getByRole('textbox', { name: 'Query' })
    await userEvent.clear(box)
    await userEvent.type(box, 'SELECT transaction, p95(duration) GROUP BY transaction')
    await userEvent.click(screen.getByRole('button', { name: 'Run' }))

    expect(await screen.findByRole('columnheader', { name: 'p95(duration)' })).toBeInTheDocument()
    expect(screen.getByRole('cell', { name: 'POST /checkout/{id}' })).toBeInTheDocument()
    expect(posted.find(Boolean)).toEqual({ query: 'SELECT transaction, p95(duration) GROUP BY transaction' })
    await waitFor(() => expect(screen.getByTestId('here').textContent).toContain('query=SELECT'))
  })

  it('runs a query the URL carries, as soon as the page opens', async () => {
    stub({ status: 200, body: { range: { from: '', to: '' }, result: { columns: [{ name: 'count(*)', kind: 'number' }], rows: [[3]], truncated: true } } })
    show('/analytics?query=' + encodeURIComponent('SELECT count(*)'))
    expect(await screen.findByRole('cell', { name: '3' })).toBeInTheDocument()
    expect(screen.getByText(/more rows matched/)).toBeInTheDocument()
  })

  it('points at where a query stopped making sense', async () => {
    stub({ status: 400, body: { error: { code: 'invalid_query', message: 'unknown field nope', pos: 7 } } })
    show('/analytics?query=' + encodeURIComponent('SELECT nope'))
    expect(await screen.findByText('unknown field nope')).toBeInTheDocument()
    expect(screen.getByText('nope', { selector: 'mark' })).toBeInTheDocument()
  })
})
