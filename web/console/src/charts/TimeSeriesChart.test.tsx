import { afterEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen } from '@testing-library/react'

import { I18nProvider } from '../i18n/I18nProvider'
import { chartCsv, TimeSeriesChart } from './TimeSeriesChart'

/*
 * The chart's two hands: a click picks the bucket under the pointer, a drag
 * hands over the stretch dragged across. jsdom has no layout, so the plot is
 * given a box: 720 wide, which is also the width it draws at before measuring.
 */

// jsdom has no PointerEvent, and without one the event carries no clientX.
if (typeof window.PointerEvent === 'undefined') {
  class PointerEventShim extends MouseEvent {
    pointerId: number
    constructor(type: string, init: PointerEventInit = {}) {
      super(type, init)
      this.pointerId = init.pointerId ?? 0
    }
  }
  ;(window as unknown as { PointerEvent: unknown }).PointerEvent = PointerEventShim
}

const timestamps = ['2026-10-13T10:00:00Z', '2026-10-13T10:01:00Z', '2026-10-13T10:02:00Z', '2026-10-13T10:03:00Z']

function draw(props: Partial<Parameters<typeof TimeSeriesChart>[0]> = {}) {
  vi.spyOn(SVGElement.prototype, 'getBoundingClientRect').mockReturnValue({
    left: 0, top: 0, width: 720, height: 168, right: 720, bottom: 168, x: 0, y: 0, toJSON: () => ({}),
  } as DOMRect)
  render(
    <I18nProvider initial="en">
      <TimeSeriesChart
        label="calls"
        timestamps={timestamps}
        format={String}
        series={[{ id: 'ok', label: 'ok', values: [1, 2, 3, 4], color: 'red', kind: 'bar' }]}
        {...props}
      />
    </I18nProvider>,
  )
  return screen.getByRole('img', { name: 'calls' })
}

afterEach(() => vi.restoreAllMocks())

describe('TimeSeriesChart', () => {
  it('picks the bucket under a click, with its bounds', () => {
    const onPick = vi.fn()
    const svg = draw({ onPick, onRange: false })
    // The plot runs from x=52 to x=706, four slots of ~163px: x=300 is the second.
    fireEvent.pointerDown(svg, { clientX: 300, button: 0, pointerId: 1 })
    fireEvent.pointerUp(svg, { clientX: 300, button: 0, pointerId: 1 })
    expect(onPick).toHaveBeenCalledWith({ index: 1, from: timestamps[1], to: timestamps[2] })
  })

  it('hands a drag over as a range, from the first bucket to the end of the last', () => {
    const onRange = vi.fn()
    const onPick = vi.fn()
    const svg = draw({ onRange, onPick })
    fireEvent.pointerDown(svg, { clientX: 60, button: 0, pointerId: 1 })
    fireEvent.pointerMove(svg, { clientX: 400, pointerId: 1 })
    fireEvent.pointerUp(svg, { clientX: 400, button: 0, pointerId: 1 })
    expect(onRange).toHaveBeenCalledWith(timestamps[0], timestamps[3])
    expect(onPick).not.toHaveBeenCalled()
  })

  it('extends the last bucket by one step', () => {
    const onPick = vi.fn()
    const svg = draw({ onPick, onRange: false })
    fireEvent.pointerDown(svg, { clientX: 700, button: 0, pointerId: 1 })
    fireEvent.pointerUp(svg, { clientX: 700, button: 0, pointerId: 1 })
    expect(onPick).toHaveBeenCalledWith({ index: 3, from: timestamps[3], to: '2026-10-13T10:04:00.000Z' })
  })

  // A sparse count — a log stream, a handful of errors — is zero in the newest
  // bucket nearly always. "All 0" beside a list of 130 lines reads as a
  // contradiction, so a count chart's legend gives the window's total.
  const counts = [
    { id: 'all', label: 'all', values: [3, 0, 2, 0], color: 'red', kind: 'bar' as const },
    { id: 'err', label: 'err', values: [1, 0, null, 0], color: 'blue', kind: 'bar' as const },
  ]
  const legendValues = () =>
    [...document.querySelectorAll('.chart-legend li')].map((li) => li.textContent)

  it('shows the newest reading in the legend by default', () => {
    draw({ series: counts, onRange: false })
    expect(legendValues()).toEqual(['all0', 'err0'])
  })

  it('shows the window total in a count legend, and the bucket under the pointer on hover', () => {
    const svg = draw({ series: counts, onRange: false, legend: 'total' })
    expect(legendValues()).toEqual(['all5', 'err1'])
    fireEvent.pointerMove(svg, { clientX: 60, pointerId: 1 })
    expect(legendValues()).toEqual(['all3', 'err1'])
    fireEvent.pointerLeave(svg)
    expect(legendValues()).toEqual(['all5', 'err1'])
  })
})

describe('TimeSeriesChart, beside another', () => {
  // "Did errors rise when latency did?" is read straight across the page:
  // every chart shows the hovered moment, only the hovered one its tooltip.
  it('echoes the hovered moment on every chart, and lets it go with the pointer', () => {
    vi.spyOn(SVGElement.prototype, 'getBoundingClientRect').mockReturnValue({
      left: 0, top: 0, width: 720, height: 168, right: 720, bottom: 168, x: 0, y: 0, toJSON: () => ({}),
    } as DOMRect)
    const line = (id: string) => [{ id, label: id, values: [1, 2, 3, 4], color: 'red', kind: 'line' as const }]
    render(
      <I18nProvider initial="en">
        <TimeSeriesChart label="latency" timestamps={timestamps} format={String} series={line('p95')} onRange={false} />
        <TimeSeriesChart label="errors" timestamps={timestamps} format={String} series={line('err')} onRange={false} />
      </I18nProvider>,
    )
    const latency = screen.getByRole('img', { name: 'latency' })
    const errors = screen.getByRole('img', { name: 'errors' })

    fireEvent.pointerMove(latency, { clientX: 400, pointerId: 1 })
    expect(latency.querySelector('.chart-cursor')).not.toBeNull()
    expect(errors.querySelector('.chart-cursor')).not.toBeNull()
    expect(document.querySelectorAll('.chart-tooltip')).toHaveLength(1)

    fireEvent.pointerLeave(latency)
    expect(document.querySelectorAll('.chart-cursor')).toHaveLength(0)
  })

  it('draws no echo for a moment outside its own window', () => {
    vi.spyOn(SVGElement.prototype, 'getBoundingClientRect').mockReturnValue({
      left: 0, top: 0, width: 720, height: 168, right: 720, bottom: 168, x: 0, y: 0, toJSON: () => ({}),
    } as DOMRect)
    const later = timestamps.map((at) => new Date(Date.parse(at) + 3_600_000).toISOString())
    const line = [{ id: 'a', label: 'a', values: [1, 2, 3, 4], color: 'red', kind: 'line' as const }]
    render(
      <I18nProvider initial="en">
        <TimeSeriesChart label="now" timestamps={timestamps} format={String} series={line} onRange={false} />
        <TimeSeriesChart label="later" timestamps={later} format={String} series={line} onRange={false} />
      </I18nProvider>,
    )
    fireEvent.pointerMove(screen.getByRole('img', { name: 'now' }), { clientX: 400, pointerId: 1 })
    expect(screen.getByRole('img', { name: 'later' }).querySelector('.chart-cursor')).toBeNull()
  })
})

describe('the numbers as a table', () => {
  it('stays for screen readers until asked for, then shows and offers CSV', () => {
    draw()
    const toggle = screen.getByRole('button', { name: 'Table' })
    expect(toggle).toHaveAttribute('aria-pressed', 'false')
    expect(screen.getByRole('table').parentElement).toHaveClass('sr-only')
    expect(screen.queryByRole('button', { name: 'Copy CSV' })).toBeNull()

    fireEvent.click(toggle)
    expect(toggle).toHaveAttribute('aria-pressed', 'true')
    expect(screen.getByRole('table').parentElement).toHaveClass('chart-table')
    expect(screen.getByRole('button', { name: 'Copy CSV' })).toBeInTheDocument()
  })

  it('writes raw values, quotes awkward names and leaves gaps empty', () => {
    const csv = chartCsv(timestamps.slice(0, 2), [
      { id: 'a', label: 'p99, ms', values: [1.5, null], color: 'red' },
      { id: 'b', label: 'ok', values: [2, 3], color: 'blue' },
    ])
    expect(csv).toBe(`time,"p99, ms",ok\n${timestamps[0]},1.5,2\n${timestamps[1]},,3`)
  })
})
