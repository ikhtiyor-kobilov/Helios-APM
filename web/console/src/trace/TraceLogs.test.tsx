import { render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter } from 'react-router'

import { TraceLogs } from './TraceLogs'
import { I18nProvider } from '../i18n/I18nProvider'

/*
 * A trace with no log line says, per service, which of the three reasons it
 * is, each with its own fix, instead of offering two as possibilities.
 */

const calls: string[] = []

function stub(coverage: unknown, ok = true) {
  calls.length = 0
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      calls.push(url)
      if (url.includes('/logs/coverage')) {
        return ok
          ? { ok: true, status: 200, statusText: '200', json: async () => ({ coverage }) }
          : { ok: false, status: 500, statusText: '500', json: async () => ({ error: 'down' }) }
      }
      return { ok: true, status: 200, statusText: '200', json: async () => ({ lines: [] }) }
    }) as unknown as typeof fetch,
  )
}

afterEach(() => vi.unstubAllGlobals())

function show() {
  return render(
    <MemoryRouter>
      <I18nProvider initial="en">
        <TraceLogs traceId="ab12" start="2026-11-25T14:36:51Z" end="2026-11-25T14:36:52Z" services={['runbook-api', 'runbook-web']} />
      </I18nProvider>
    </MemoryRouter>,
  )
}

describe('a trace with no log line', () => {
  it('names the reason for each of its services and each fix once', async () => {
    stub({ 'runbook-api': 'untraced', 'runbook-web': 'no_error' })
    show()

    expect(await screen.findByText('runbook-api sent logs, and none carried a trace id.')).toBeInTheDocument()
    expect(screen.getByText('runbook-web logs carry trace ids, and it wrote none during this request.')).toBeInTheDocument()
    expect(screen.getByText(/Put the trace context into the logs/)).toBeInTheDocument()
    expect(screen.queryByText(/Either the service/)).toBeNull()

    const asked = new URL(calls.find((url) => url.includes('/logs/coverage'))!, 'http://x')
    expect(asked.searchParams.getAll('service')).toEqual(['runbook-api', 'runbook-web'])
  })

  it('states only the fact when the reasons cannot be read', async () => {
    stub(null, false)
    show()

    expect(await screen.findByText('No log line in this window carries the trace id.')).toBeInTheDocument()
  })
})
