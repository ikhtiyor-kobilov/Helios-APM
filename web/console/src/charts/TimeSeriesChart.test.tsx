import { afterEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen } from '@testing-library/react'

import { I18nProvider } from '../i18n/I18nProvider'
import { TimeSeriesChart } from './TimeSeriesChart'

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
