import { render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter } from 'react-router'

import { BusinessPanel, ImpactLine } from './BusinessImpact'
import { I18nProvider } from '../i18n/I18nProvider'
import { QueryProvider } from '../state/query'

function stub(report: unknown) {
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => ({ ok: true, status: 200, statusText: '200', json: async () => ({ report }) })),
  )
}

function wrap(node: React.ReactNode) {
  return render(
    <MemoryRouter initialEntries={['/services/checkout?range=1h']}>
      <I18nProvider initial="en">
        <QueryProvider>{node}</QueryProvider>
      </I18nProvider>
    </MemoryRouter>,
  )
}

const empty = { calls: 100, failed: 2, users: 0, users_failed: 0, value_ok: 0, value_failed: 0 }

afterEach(() => vi.unstubAllGlobals())

describe('business impact', () => {
  it('says who a failure touched and what it cost', async () => {
    stub({
      service: 'checkout',
      total: { calls: 4, failed: 2, users: 3, users_failed: 1, value_ok: 110, value_failed: 81, currency: 'USD' },
      operations: [
        {
          name: 'POST /checkout',
          calls: 4,
          failed: 2,
          users: 3,
          users_failed: 1,
          value_ok: 110,
          value_failed: 81,
          currency: 'USD',
        },
      ],
      value_attributes: [],
      user_attributes: [],
    })
    wrap(<BusinessPanel service="checkout" refreshMs={0} />)

    expect(await screen.findByText(/1 of 3 customers/)).toBeInTheDocument()
    expect(screen.getByText(/\$81 failed to go through/)).toBeInTheDocument()
    expect(screen.getByText('POST /checkout')).toBeInTheDocument()
  })

  it('renders nothing when the spans carry no customer and no money', async () => {
    stub({ service: 'checkout', total: empty, operations: [], value_attributes: [], user_attributes: [] })
    const { container } = wrap(<ImpactLine service="checkout" from="2026-09-01T00:00:00Z" to="2026-09-01T01:00:00Z" />)
    await new Promise((resolve) => setTimeout(resolve, 20))
    expect(container.textContent).toBe('')
  })
})
