import { afterEach, describe, expect, it, vi } from 'vitest'
import { act, fireEvent, render, screen } from '@testing-library/react'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router'

import { I18nProvider } from '../i18n/I18nProvider'
import { QueryProvider } from '../state/query'
import { TimeScrubber, livePreset, scrubSpan, scrubWindow } from './TimeScrubber'

/* Time travel lands in the URL, as every window does: a slide that does not
   reach ?range/?from/?to did not move any page. */

describe('scrubber arithmetic', () => {
  it('reaches a day back for short windows, a week for wide ones, not past retention', () => {
    expect(scrubSpan(15 * 60)).toBe(86400)
    expect(scrubSpan(24 * 3600)).toBe(7 * 86400)
    expect(scrubSpan(7 * 86400)).toBeNull()
  })

  it('keeps the width and moves the end', () => {
    const now = Date.parse('2026-12-12T12:00:00Z')
    expect(scrubWindow(900, 3600, now)).toEqual({ from: '2026-12-12T10:45:00.000Z', to: '2026-12-12T11:00:00.000Z' })
  })

  it('returns a slid window to the nearest preset', () => {
    expect(livePreset(900)).toBe('15m')
    expect(livePreset(3500)).toBe('1h')
  })
})

function Here() {
  const { search } = useLocation()
  return <p data-testid="here">{search}</p>
}

function renderAt(path: string) {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string) => {
      const body = String(url).includes('/incidents')
        ? { incidents: [{ id: 7, title: 'orders error rate', started_at: new Date(Date.now() - 3 * 3600_000).toISOString() }] }
        : String(url).includes('/changes')
          ? { changes: [] }
          : { services: [] }
      return { ok: true, status: 200, statusText: '200', json: async () => body } as Response
    }),
  )
  return render(
    <MemoryRouter initialEntries={[path]}>
      <I18nProvider initial="en">
        <QueryProvider>
          <TimeScrubber />
          <Routes>
            <Route path="*" element={<Here />} />
          </Routes>
        </QueryProvider>
      </I18nProvider>
    </MemoryRouter>,
  )
}

afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

describe('TimeScrubber', () => {
  it('slides the window into the past once the drag rests, and Live brings it back', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    renderAt('/?range=15m')
    fireEvent.change(screen.getByRole('slider'), { target: { value: String(-2 * 3600) } })
    await act(async () => vi.advanceTimersByTime(500))
    const search = screen.getByTestId('here').textContent ?? ''
    expect(search).toContain('range=abs')
    const width = (Date.parse(new URLSearchParams(search).get('to')!) - Date.parse(new URLSearchParams(search).get('from')!)) / 1000
    expect(width).toBe(900)

    fireEvent.click(screen.getByRole('button', { name: 'Live' }))
    await act(async () => vi.advanceTimersByTime(500))
    expect(screen.getByTestId('here').textContent).toContain('range=15m')
  })

  it('puts an incident on the track and jumps to it', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    renderAt('/?range=15m')
    const mark = await screen.findByRole('button', { name: /Incident: orders error rate/ })
    fireEvent.click(mark)
    await act(async () => vi.advanceTimersByTime(500))
    const params = new URLSearchParams(screen.getByTestId('here').textContent ?? '')
    const centre = (Date.parse(params.get('from')!) + Date.parse(params.get('to')!)) / 2
    expect(Math.abs(centre - (Date.now() - 3 * 3600_000))).toBeLessThan(120_000)
  })
})
