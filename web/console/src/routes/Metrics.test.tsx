import { afterEach, describe, expect, it, vi } from 'vitest'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'

import { QueryProvider } from '../state/query'
import { formatMetricValue, Metrics } from './Metrics'

/*
 * Only the value formatter is unit-tested here. It is the part with a decision
 * in it: bytes and seconds are unreadable raw, and every other unit is shown as
 * the exporter sent it rather than converted by a guess.
 */

describe('formatMetricValue', () => {
  it('scales bytes to the unit a person reads', () => {
    expect(formatMetricValue(512, 'By')).toBe('512 B')
    expect(formatMetricValue(4 * 1024 * 1024 * 1024, 'By')).toBe('4.0 GiB')
  })

  it('shows sub-second durations in milliseconds', () => {
    expect(formatMetricValue(0.0032, 's')).toBe('3.2 ms')
    expect(formatMetricValue(2.5, 's')).toBe('2.50 s')
  })

  it('leaves a unit it does not understand alone', () => {
    // Inventing a conversion for an unknown unit would be worse than the raw
    // number: the reader can at least check the raw one against the exporter.
    expect(formatMetricValue(0.42, 'ratio')).toBe('0.42')
    expect(formatMetricValue(1500, '{requests}')).toBe('1500')
  })

  // prod edgeproof-robot: the threads axis read "15,00" and the CPU axis
  // "0,015" beside a table that said "0,84%".
  it('drops trailing zeros and says a utilization as a share', () => {
    expect(formatMetricValue(15, '{thread}')).toBe('15')
    expect(formatMetricValue(11.25, '{thread}')).toBe('11.25')
    expect(formatMetricValue(0.0084, '1', 'process.cpu.utilization')).toBe('0.84%')
    expect(formatMetricValue(0.0084, '1', 'process.cpu.time')).toBe('0.0084')
  })

  it('renders a value that is not a number as an em dash', () => {
    expect(formatMetricValue(Number.NaN, '')).toBe('—')
  })
})

/*
 * The explorer's own filter had a placeholder and no name. The placeholder is
 * the affordance here — the box sits under a panel heading in a narrow rail,
 * and a second line of visible label would cost more than it explains — so the
 * name is an aria-label. What matters is that there is one.
 */

let urls: string[]

function stubMetrics() {
  urls = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      urls.push(url)
      const body = url.includes('/metrics/names')
        ? { names: ['process.cpu.seconds'] }
        : url.includes('/metrics/series')
          ? { series: [] }
          : url.includes('/services')
            ? { range: {}, services: [] }
            : { status: 'ok' }
      return new Response(JSON.stringify(body), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      })
    }),
  )
}

afterEach(() => vi.unstubAllGlobals())

describe('the metric explorer', () => {
  it('names its filter box', async () => {
    stubMetrics()
    render(
      <MemoryRouter initialEntries={['/metrics']}>
        <QueryProvider>
          <Metrics />
        </QueryProvider>
      </MemoryRouter>,
    )

    const filter = await screen.findByLabelText('Filter metrics by name')
    await userEvent.type(filter, 'cpu')

    await waitFor(() => expect(urls.some((url) => url.includes('q=cpu'))).toBe(true))
  })

  /*
   * Picking a metric sets its name and clears the previous break-down in one
   * click. As two setSearchParams calls, the second started from the URL the
   * click was made on and wrote the name back out, so the picker did nothing.
   */
  it('charts the metric that was picked', async () => {
    const user = userEvent.setup()
    stubMetrics()
    render(
      <MemoryRouter initialEntries={['/metrics?group_by=host']}>
        <QueryProvider>
          <Metrics />
        </QueryProvider>
      </MemoryRouter>,
    )

    await user.click(await screen.findByRole('button', { name: 'process.cpu.seconds' }))

    await waitFor(() =>
      expect(urls.some((url) => url.includes('/metrics/query') && url.includes('name=process.cpu.seconds'))).toBe(true),
    )
    expect(urls.some((url) => url.includes('/metrics/query') && url.includes('group_by'))).toBe(false)
  })

  /*
   * The aggregation is the one control here somebody can set wrong without the
   * chart looking wrong: a maximum and an average over the same bucket are
   * both plausible pictures of a metric and only one of them answers the
   * question being asked. A native `<option>` could carry only its own name,
   * so this page offered "Average / Maximum / Minimum / Sum" and no way to
   * find out what that meant.
   */
  it('says what each aggregation does to the samples', async () => {
    const user = userEvent.setup()
    stubMetrics()
    render(
      <MemoryRouter initialEntries={['/metrics?name=process.cpu.seconds']}>
        <QueryProvider>
          <Metrics />
        </QueryProvider>
      </MemoryRouter>,
    )

    await user.click(await screen.findByRole('combobox', { name: 'Aggregation' }))

    expect(screen.getByRole('option', { name: /Average/ })).toHaveTextContent(
      'the mean of the samples in each bucket',
    )
    expect(screen.getByRole('option', { name: /Maximum/ })).toHaveTextContent('spikes survive')
  })

  it('offers a break-down that says what breaking down does', async () => {
    const user = userEvent.setup()
    stubMetrics()
    render(
      <MemoryRouter initialEntries={['/metrics?name=process.cpu.seconds']}>
        <QueryProvider>
          <Metrics />
        </QueryProvider>
      </MemoryRouter>,
    )

    await user.click(await screen.findByRole('combobox', { name: 'Break down by' }))
    expect(screen.getByRole('option', { name: /Nothing/ })).toHaveTextContent(
      'every series in one line',
    )
  })
})
