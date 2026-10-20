import { render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter } from 'react-router'

import { SamplingNote } from './SamplingNote'
import { I18nProvider } from '../i18n/I18nProvider'
import { QueryProvider } from '../state/query'

function show(health: unknown) {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const body = String(input).includes('/health') ? health : {}
      return { ok: true, status: 200, statusText: '200', json: async () => body }
    }) as unknown as typeof fetch,
  )
  return render(
    <MemoryRouter>
      <I18nProvider initial="en">
        <QueryProvider>
          <SamplingNote />
        </QueryProvider>
      </I18nProvider>
    </MemoryRouter>,
  )
}

afterEach(() => vi.unstubAllGlobals())

describe('SamplingNote', () => {
  it('says the counts are of kept traces while sampling is on', async () => {
    show({ status: 'ok', version: 't', sampling: { enabled: true, probability: 0.1 } })
    expect(await screen.findByRole('note')).toHaveTextContent('10% of the rest')
  })

  it('says nothing when sampling is off', async () => {
    show({ status: 'ok', version: 't', sampling: { enabled: false } })
    await new Promise((resolve) => setTimeout(resolve, 50))
    expect(screen.queryByRole('note')).not.toBeInTheDocument()
  })
})
