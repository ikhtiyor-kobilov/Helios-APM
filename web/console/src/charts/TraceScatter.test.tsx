import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'
import { describe, expect, it } from 'vitest'

import { I18nProvider } from '../i18n/I18nProvider'
import { TraceScatter, logScale } from './TraceScatter'
import type { TraceSummary } from '../lib/api'

const trace = (id: string, minute: number, ms: number, errors = 0): TraceSummary => ({
  trace_id: id,
  start: new Date(Date.UTC(2026, 9, 30, 12, minute)).toISOString(),
  end: new Date(Date.UTC(2026, 9, 30, 12, minute)).toISOString(),
  duration_ns: ms * 1e6,
  root_service: 'gateway',
  root_operation: 'GET /',
  span_count: 3,
  error_count: errors,
  services: ['gateway'],
  environment: 'prod',
})

describe('TraceScatter', () => {
  it('draws every trace as a link to it', () => {
    render(
      <I18nProvider>
        <MemoryRouter>
          <TraceScatter
            traces={[trace('a1', 1, 20), trace('b2', 5, 400, 2), trace('c3', 9, 3000)]}
            from={new Date(Date.UTC(2026, 9, 30, 12, 0)).toISOString()}
            to={new Date(Date.UTC(2026, 9, 30, 12, 10)).toISOString()}
            search="?range=15m"
          />
        </MemoryRouter>
      </I18nProvider>,
    )
    const links = screen.getAllByRole('link')
    expect(links).toHaveLength(3)
    // Failed traces are drawn last, on top.
    expect(links[2]).toHaveAttribute('href', '/traces/b2?range=15m')
    expect(document.querySelectorAll('.scatter-dot-error')).toHaveLength(1)
  })
})

describe('TraceScatter from the keyboard', () => {
  it('is one tab stop, walked with the arrows in time order', async () => {
    const user = userEvent.setup()
    render(
      <I18nProvider>
        <MemoryRouter>
          <TraceScatter
            traces={[trace('late', 9, 3000), trace('early', 1, 20, 1), trace('mid', 5, 400)]}
            from={new Date(Date.UTC(2026, 9, 30, 12, 0)).toISOString()}
            to={new Date(Date.UTC(2026, 9, 30, 12, 10)).toISOString()}
            search=""
          />
        </MemoryRouter>
      </I18nProvider>,
    )
    expect(screen.getAllByRole('link').filter((link) => link.getAttribute('tabindex') === '0')).toHaveLength(1)

    await user.tab()
    expect(document.activeElement).toHaveAttribute('href', '/traces/early')
    await user.keyboard('{ArrowRight}')
    expect(document.activeElement).toHaveAttribute('href', '/traces/mid')
    await user.keyboard('{End}')
    expect(document.activeElement).toHaveAttribute('href', '/traces/late')
    await user.keyboard('{ArrowLeft}')
    expect(document.activeElement).toHaveAttribute('href', '/traces/mid')
  })
})

describe('logScale', () => {
  it('spans whole decades around the durations', () => {
    const { low, high } = logScale([20e6, 3e9])
    expect(low).toBe(1e7)
    expect(high).toBe(1e10)
  })

  it('keeps at least two decades, so the dots do not squash into a line', () => {
    const { low, high, ticks } = logScale([40e6, 60e6])
    expect(high / low).toBe(100)
    expect(ticks).toContain(2e6 * 10)
  })
})
