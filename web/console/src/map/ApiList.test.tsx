import { render, screen, within } from '@testing-library/react'
import { MemoryRouter } from 'react-router'
import { describe, expect, it } from 'vitest'

import { I18nProvider } from '../i18n/I18nProvider'
import { ApiList } from './ApiList'
import type { OperationSummary } from '../lib/api'

const op = (name: string, kind: string, calls: number, errors = 0): OperationSummary => ({
  name,
  kind,
  calls,
  errors,
  error_rate: calls ? errors / calls : 0,
  calls_per_sec: calls / 900,
  latency: { p50_ns: 1e6, p95_ns: 5e6, p99_ns: 9e6 },
})

function show(operations: OperationSummary[]) {
  render(
    <I18nProvider>
      <MemoryRouter>
        <ApiList service="orders" operations={operations} />
      </MemoryRouter>
    </I18nProvider>,
  )
}

describe('a tier’s endpoints on the map', () => {
  it('lists what the service serves, busiest first, each opening its traces', () => {
    show([op('GET /orders', 'server', 50), op('POST /orders', 'server', 900, 30), op('SELECT stock', 'client', 5000)])
    const links = within(screen.getByRole('list')).getAllByRole('link')
    // Its client spans are calls to others, not endpoints of its own.
    expect(links).toHaveLength(2)
    expect(links[0]).toHaveTextContent('POST /orders')
    expect(links[0]).toHaveAttribute('href', '/traces?service=orders&operation=POST+%2Forders')
  })

  it('falls back to every operation when nothing is served', () => {
    show([op('cron sweep', 'internal', 10)])
    expect(screen.getByText('cron sweep')).toBeInTheDocument()
  })

  it('links to the full list when there are more than it shows', () => {
    show(Array.from({ length: 14 }, (_, i) => op(`GET /r${i}`, 'server', 100 - i)))
    expect(within(screen.getByRole('list')).getAllByRole('link')).toHaveLength(10)
    expect(screen.getByRole('link', { name: /14/ })).toHaveAttribute('href', '/services/orders?tab=operations')
  })
})
