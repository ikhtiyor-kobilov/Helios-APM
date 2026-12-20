import { act, render } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { BrandMark } from './BrandMark'
import { ThemeProvider } from './ThemeProvider'
import { skyPhase, type SkyPhase } from './sky'

const at = (hours: number, minutes = 0) => new Date(2026, 8, 16, hours, minutes, 0, 0)

/* The sky's edges depend on the machine's time zone, so the tests find them. */
function findMinute(test: (phase: SkyPhase, next: SkyPhase) => boolean): Date {
  for (let minute = 0; minute < 24 * 60; minute++) {
    const time = at(0, minute)
    if (test(skyPhase(time), skyPhase(at(0, minute + 1)))) return time
  }
  throw new Error('no such minute')
}

function drawAt(time: Date) {
  vi.setSystemTime(time)
  const { container } = render(<BrandMark />)
  return container.querySelector('.brand-mark') as HTMLElement
}

describe('the mark beside the wordmark', () => {
  beforeEach(() => vi.useFakeTimers())
  afterEach(() => vi.useRealTimers())

  it('is the sun while it is light out', () => {
    const mark = drawAt(at(12))
    expect(mark.dataset.phase).toBe('day')
    expect(mark.querySelector('[data-body="sun"]')).not.toBeNull()
    expect(mark.querySelector('[data-body="moon"]')).toBeNull()
  })

  it('is the moon while it is not', () => {
    const mark = drawAt(at(23))
    expect(mark.dataset.phase).toBe('night')
    expect(mark.querySelector('[data-body="moon"]')).not.toBeNull()
    expect(mark.querySelector('[data-body="sun"]')).toBeNull()
  })

  it('keeps the sun through dawn and dusk, in those hours colours', () => {
    const dawn = findMinute((phase) => phase === 'dawn')
    const dusk = findMinute((phase) => phase === 'dusk')
    expect(drawAt(dawn).dataset.phase).toBe('dawn')
    expect(drawAt(dawn).querySelector('[data-body="sun"]')).not.toBeNull()
    expect(drawAt(dusk).dataset.phase).toBe('dusk')
  })

  it('sets itself when the sky changes, without being reloaded', () => {
    const lastOfDusk = findMinute((phase, next) => phase === 'dusk' && next === 'night')
    const mark = drawAt(lastOfDusk)
    expect(mark.querySelector('[data-body="sun"]')).not.toBeNull()

    act(() => void vi.advanceTimersByTime(60_000))

    expect(mark.dataset.phase).toBe('night')
    expect(mark.querySelector('[data-body="moon"]')).not.toBeNull()
  })

  /* A laptop that was shut at midnight and opened at nine had its timer
     paused with it, so the mark would still be the moon at nine in the
     morning. Coming back to the tab is the moment to look at the clock. */
  it('catches up when a slept machine comes back', () => {
    const mark = drawAt(at(23))
    expect(mark.querySelector('[data-body="moon"]')).not.toBeNull()

    vi.setSystemTime(at(9))
    act(() => void document.dispatchEvent(new Event('visibilitychange')))

    expect(mark.dataset.phase).toBe('day')
    expect(mark.querySelector('[data-body="sun"]')).not.toBeNull()
  })

  /* The tab is the same logo at a sixteenth of the size, and a tab strip
     full of suns at two in the morning is the thing this change is about. */
  it('turns the tab icon over with it', () => {
    const link = document.createElement('link')
    link.setAttribute('rel', 'icon')
    link.setAttribute('href', '/favicon.svg')
    document.head.append(link)

    drawAt(at(23))
    expect(link.getAttribute('href')).toBe('/favicon-night.svg')

    vi.setSystemTime(at(9))
    act(() => void document.dispatchEvent(new Event('visibilitychange')))
    expect(link.getAttribute('href')).toBe('/favicon.svg')

    link.remove()
  })

  it('follows a theme chosen by hand: the sun at night in the day theme, the moon at noon in the night theme', () => {
    const drawIn = (choice: string, time: Date) => {
      window.localStorage.setItem('helios.theme', choice)
      vi.setSystemTime(time)
      const { container, unmount } = render(<ThemeProvider><BrandMark /></ThemeProvider>)
      const body = container.querySelector('[data-body]')?.getAttribute('data-body')
      unmount()
      return body
    }
    expect(drawIn('day', at(2))).toBe('sun')
    expect(drawIn('night', at(12))).toBe('moon')
    expect(drawIn('auto', at(2))).toBe('moon')
    window.localStorage.removeItem('helios.theme')
  })

  it('leaves no timer behind when the shell unmounts', () => {
    vi.setSystemTime(at(12))
    const { unmount } = render(<BrandMark />)
    unmount()
    expect(vi.getTimerCount()).toBe(0)
  })
})
