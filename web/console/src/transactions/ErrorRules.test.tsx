import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { I18nProvider } from '../i18n/I18nProvider'
import { ToastProvider } from '../ui/Toast'
import type { ErrorRule } from '../lib/api'
import { ErrorRules } from './ErrorRules'

/*
 * Error detection: the failures that are not errors, kept beside the
 * transactions that are not business transactions.
 */

let calls: { url: string; method: string; body: unknown }[] = []

function stub() {
  calls = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      const method = init?.method ?? 'GET'
      calls.push({ url, method, body: init?.body ? JSON.parse(String(init.body)) : undefined })
      const body = method === 'POST' ? { id: 9, ...(calls.at(-1)!.body as object) } : null
      return { ok: true, status: method === 'DELETE' ? 204 : 201, statusText: '', json: async () => body } as Response
    }),
  )
}

afterEach(() => vi.unstubAllGlobals())

const notFound: ErrorRule = {
  id: 3,
  service: '',
  kind: 'http_status',
  match: '404',
  note: '',
  created_at: '2026-10-16T00:00:00Z',
}

function show(rules: ErrorRule[], mayEdit = true, onChange = vi.fn()) {
  render(
    <I18nProvider initial="en">
      <ToastProvider>
        <ErrorRules rules={rules} services={['cart', 'checkout']} mayEdit={mayEdit} onChange={onChange} />
      </ToastProvider>
    </I18nProvider>,
  )
  return onChange
}

describe('ErrorRules', () => {
  it('lists each rule with what it matches and where', async () => {
    show([notFound, { ...notFound, id: 4, service: 'cart', kind: 'exception', match: '*.ValidationError' }])
    await userEvent.click(screen.getByText('Not errors'))
    expect(screen.getByText('HTTP 404')).toBeInTheDocument()
    expect(screen.getByText('*.ValidationError')).toBeInTheDocument()
    expect(screen.getByText('cart')).toBeInTheDocument()
  })

  it('adds an exception rule for one service', async () => {
    stub()
    const onChange = show([])
    await userEvent.click(screen.getByText('Not errors'))
    await userEvent.click(screen.getByRole('combobox', { name: 'What to match' }))
    await userEvent.click(screen.getByRole('option', { name: 'Exception type' }))
    await userEvent.type(screen.getByRole('textbox', { name: 'Exception type or pattern' }), 'app.NotFound')
    await userEvent.click(screen.getByRole('combobox', { name: 'Service' }))
    await userEvent.click(screen.getByRole('option', { name: 'checkout' }))
    await userEvent.click(screen.getByRole('button', { name: 'Not an error' }))

    await waitFor(() => expect(onChange).toHaveBeenCalled())
    const post = calls.find((c) => c.method === 'POST')!
    expect(post.url).toContain('/error-rules')
    expect(post.body).toEqual({ service: 'checkout', kind: 'exception', match: 'app.NotFound' })
  })

  // A classic APM's message condition: the type only with this text in its
  // root cause's message.
  it('adds an exception rule with a message condition, and says both', async () => {
    stub()
    const onChange = show([{ ...notFound, id: 5, kind: 'exception', match: 'java.lang.RuntimeException', message: 'invalid format' }])
    await userEvent.click(screen.getByText('Not errors'))
    expect(screen.getByText('java.lang.RuntimeException with “invalid format”')).toBeInTheDocument()

    await userEvent.click(screen.getByRole('combobox', { name: 'What to match' }))
    await userEvent.click(screen.getByRole('option', { name: 'Exception type' }))
    await userEvent.type(screen.getByRole('textbox', { name: 'Exception type or pattern' }), 'app.Rejected')
    await userEvent.type(screen.getByRole('textbox', { name: 'Message contains (optional)' }), 'card expired')
    await userEvent.click(screen.getByRole('button', { name: 'Not an error' }))

    await waitFor(() => expect(onChange).toHaveBeenCalled())
    expect(calls.find((c) => c.method === 'POST')!.body).toEqual({ service: '', kind: 'exception', match: 'app.Rejected', message: 'card expired' })
  })

  it('removes a rule', async () => {
    stub()
    const onChange = show([notFound])
    await userEvent.click(screen.getByText('Not errors'))
    await userEvent.click(screen.getByRole('button', { name: 'Count HTTP 404 as an error again' }))
    await waitFor(() => expect(onChange).toHaveBeenCalled())
    expect(calls.find((c) => c.method === 'DELETE')!.url).toContain('/error-rules/3')

    // Removed without a question, so the toast can put it back.
    await userEvent.click(await screen.findByRole('button', { name: 'Undo' }))
    await waitFor(() => expect(calls.find((c) => c.method === 'POST')?.body).toEqual({ service: '', kind: 'http_status', match: '404' }))
  })

  it('offers no form to a reader who may not edit', async () => {
    show([notFound], false)
    await userEvent.click(screen.getByText('Not errors'))
    expect(screen.queryByRole('button', { name: 'Not an error' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /again/ })).not.toBeInTheDocument()
  })
})
