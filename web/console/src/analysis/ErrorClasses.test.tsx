import { render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter } from 'react-router'

import { ErrorClasses } from './ErrorClasses'
import { I18nProvider } from '../i18n/I18nProvider'
import { QueryProvider } from '../state/query'

/*
 * The panel that turns "2% of requests are failing" into "four hundred
 * timeouts against one database".
 */

function stub(body: Record<string, unknown>) {
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => ({
      ok: true,
      status: 200,
      statusText: '200',
      json: async () => body,
    })) as unknown as typeof fetch,
  )
}

function show() {
  return render(
    <MemoryRouter initialEntries={['/services/checkout?range=1h']}>
      <I18nProvider initial="en">
        <QueryProvider>
          <ErrorClasses service="checkout" refreshMs={0} />
        </QueryProvider>
      </I18nProvider>
    </MemoryRouter>,
  )
}

afterEach(() => vi.unstubAllGlobals())

describe('what is failing', () => {
  it('names the failure and links to a trace of it', async () => {
    stub({
      errors: [
        {
          service: 'checkout',
          operation: 'POST /checkout',
          type: 'TimeoutError',
          message: 'orders-db timed out after ?ms',
          occurrences: 412,
          first_seen: '2026-09-16T03:00:00Z',
          last_seen: '2026-09-16T03:59:00Z',
          sample_trace: 'abc123',
        },
      ],
    })

    show()

    await waitFor(() => expect(screen.getByText('TimeoutError')).toBeInTheDocument())
    expect(screen.getByText('412×')).toBeInTheDocument()
    // One click from the row to the thing itself, rather than a trace search
    // that might not find it.
    expect(screen.getByRole('link', { name: 'Open a trace' })).toHaveAttribute(
      'href',
      '/traces/abc123',
    )
  })

  it('still shows a failure that threw nothing', async () => {
    // A returned error or a 500 with nothing thrown has no exception type. It
    // is still the thing going wrong, and it is usually the harder one to
    // find.
    stub({
      errors: [
        {
          service: 'checkout',
          operation: 'POST /checkout',
          message: 'payment declined',
          occurrences: 9,
          first_seen: '2026-09-16T03:00:00Z',
          last_seen: '2026-09-16T03:10:00Z',
          sample_trace: '0000000000000000',
        },
      ],
    })

    show()

    await waitFor(() => expect(screen.getByText('payment declined')).toBeInTheDocument())
    // An all-zero id is a trace the store kept nothing for. A link to it is a
    // link to a 404.
    expect(screen.queryByRole('link', { name: 'Open a trace' })).not.toBeInTheDocument()
  })

  it('opens the whole problem from the row, not only a trace of it', async () => {
    stub({
      errors: [
        {
          service: 'checkout',
          operation: 'POST /checkout',
          type: 'TimeoutError',
          message: 'db timed out',
          occurrences: 4,
          first_seen: '2026-09-16T03:00:00Z',
          last_seen: '2026-09-16T03:10:00Z',
          sample_trace: 'abc123',
        },
      ],
    })

    show()

    const link = await screen.findByRole('link', { name: 'TimeoutError' })
    expect(link.getAttribute('href')).toMatch(/^\/problem\?/)
    expect(link.getAttribute('href')).toContain('type=TimeoutError')
  })

  it('says a quiet window is quiet rather than showing an empty list', async () => {
    stub({ errors: [] })
    show()

    await waitFor(() => expect(screen.getByText('Nothing failed in this window')).toBeInTheDocument())
  })
  // The service page listed "connect ECONNREFUSED ?.?.?.?:?": the row's key.
  it('shows a network failure as the service recorded it, by its real message, not its key', async () => {
    stub({
      errors: [
        {
          service: 'runbook-web',
          operation: 'GET',
          kind: 'client',
          type: 'ECONNREFUSED',
          message: 'connect ECONNREFUSED ?.?.?.?:?',
          sample_message: 'connect ECONNREFUSED 10.0.3.9:4000',
          plain: { key: 'say.failure.refused.at', args: { target: 'api:4000', address: '10.0.3.9:4000' } },
          occurrences: 5,
          first_seen: '2026-09-16T03:00:00Z',
          last_seen: '2026-09-16T03:59:00Z',
          sample_trace: 'abc123',
        },
      ],
    })

    show()

    expect(await screen.findByText('connect ECONNREFUSED 10.0.3.9:4000')).toBeInTheDocument()
    expect(screen.getByText('ECONNREFUSED')).toBeInTheDocument()
    // A sentence written about the error is not shown in its place.
    expect(document.body.textContent).not.toMatch(/refused the connection/)
    expect(document.body.textContent).not.toMatch(/\?\.\?/)
  })
})
