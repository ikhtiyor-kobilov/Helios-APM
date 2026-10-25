import { fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter } from 'react-router'

import { RequestDrawer } from './RequestDrawer'
import { I18nProvider } from '../i18n/I18nProvider'
import { QueryProvider } from '../state/query'

/*
 * Data collectors in the request list: each business attribute is a column,
 * and its value narrows the list to itself.
 */

function request(over: Record<string, unknown> = {}) {
  return {
    trace_id: '0af7651916cd43dd8448eb211c80319c',
    ts: '2026-10-26T10:00:00Z',
    service: 'notes',
    operation: 'GET /notes',
    duration_ns: 30e6,
    status: 'ok',
    category: 'normal',
    ...over,
  }
}

function stub(requests: unknown[]) {
  const urls: URL[] = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: string) => {
      urls.push(new URL(input, 'http://x'))
      return { ok: true, status: 200, statusText: '200', json: async () => ({ requests }) }
    }) as unknown as typeof fetch,
  )
  return urls
}

function show(drill: { category: ''; attr?: string }, onDrill = vi.fn()) {
  render(
    <MemoryRouter initialEntries={['/services/notes?range=1h']}>
      <I18nProvider initial="en">
        <QueryProvider>
          <RequestDrawer drill={drill} scope={{ services: ['notes'] }} title="notes" onClose={() => {}} onDrill={onDrill} />
        </QueryProvider>
      </I18nProvider>
    </MemoryRouter>,
  )
  return onDrill
}

afterEach(() => vi.unstubAllGlobals())

describe('data collectors in the request drawer', () => {
  it('shows each collected attribute as a column, a dash where a request did not set it', async () => {
    stub([request({ collected: { 'user.id': 'u-42', tenant: 'acme' } }), request({ trace_id: '1af7651916cd43dd8448eb211c80319c' })])
    show({ category: '' })

    expect(await screen.findByRole('columnheader', { name: 'user.id' })).toBeTruthy()
    expect(screen.getByRole('columnheader', { name: 'tenant' })).toBeTruthy()
    expect(screen.getAllByText('—')).toHaveLength(2)
  })

  it('narrows the list to a value when it is clicked', async () => {
    stub([request({ collected: { tenant: 'acme' } })])
    const onDrill = show({ category: '' })

    fireEvent.click(await screen.findByRole('button', { name: 'acme' }))
    expect(onDrill).toHaveBeenCalledWith({ category: '', attr: 'tenant=acme' })
  })

  it('asks the server for the value and offers the way back', async () => {
    const urls = stub([])
    const onDrill = show({ category: '', attr: 'tenant=acme' })

    fireEvent.click(await screen.findByRole('button', { name: /not only tenant=acme/ }))
    expect(urls[0]?.searchParams.get('attr')).toBe('tenant=acme')
    expect(onDrill).toHaveBeenCalledWith({ category: '', attr: undefined })
  })
})
