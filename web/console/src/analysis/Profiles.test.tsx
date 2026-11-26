import { render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter } from 'react-router'

import { Profiles, formatProfileValue } from './Profiles'
import { I18nProvider } from '../i18n/I18nProvider'
import { QueryProvider } from '../state/query'

function stub(body: unknown) {
  const urls: string[] = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string) => {
      urls.push(String(url))
      return { ok: true, status: 200, statusText: '200', json: async () => body }
    }) as unknown as typeof fetch,
  )
  return urls
}

function show() {
  return render(
    <MemoryRouter initialEntries={['/services/checkout?range=1h']}>
      <I18nProvider initial="en">
        <QueryProvider>
          <Profiles service="checkout" refreshMs={0} />
        </QueryProvider>
      </I18nProvider>
    </MemoryRouter>,
  )
}

afterEach(() => vi.unstubAllGlobals())

describe('the profiles panel', () => {
  it('ranks the functions by their own time and names the hot line', async () => {
    const urls = stub({
      range: { from: '', to: '' },
      kinds: [
        { profile_type: 'cpu', sample_type: 'cpu', unit: 'nanoseconds', samples: 3, profiles: 2 },
        { profile_type: 'heap', sample_type: 'inuse_space', unit: 'bytes', samples: 1, profiles: 1 },
      ],
      profile_type: 'cpu',
      sample_type: 'cpu',
      unit: 'nanoseconds',
      total: 400_000_000,
      functions: [
        { function: 'main.hash', self: 300_000_000, total: 300_000_000 },
        { function: 'main.walk', self: 100_000_000, total: 400_000_000 },
      ],
      lines: [{ function: 'main.hash', location: 'hash.go:99', self: 300_000_000 }],
    })
    show()

    await waitFor(() => expect(screen.getByText('hash.go:99')).toBeInTheDocument())
    expect(screen.getByText('Total 400 ms in 2 profiles')).toBeInTheDocument()
    expect(screen.getAllByText('75%').length).toBeGreaterThan(0)
    expect(urls[0]).toContain('/services/checkout/profiles')
  })

  it('says the service sent none, and how to send one', async () => {
    stub({ range: { from: '', to: '' }, kinds: [], total: 0, functions: [], lines: [] })
    show()

    await waitFor(() => expect(screen.getByText('This service sent no profile in this window')).toBeInTheDocument())
    expect(screen.getByText(/POST \/api\/v1\/ingest\/profiles\?service=checkout&type=cpu/)).toBeInTheDocument()
  })
})

describe('formatProfileValue', () => {
  it('reads each unit the way the rest of the console does', () => {
    expect(formatProfileValue(2_500_000, 'nanoseconds')).toBe('2.5 ms')
    expect(formatProfileValue(4096, 'bytes')).toBe('4.00 KiB')
    expect(formatProfileValue(12, 'count')).toBe('12')
    expect(formatProfileValue(7, 'objects')).toBe('7 objects')
  })
})
