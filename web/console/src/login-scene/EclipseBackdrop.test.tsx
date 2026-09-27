import { act, render, waitFor } from '@testing-library/react'
import { createRef } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { EclipseBackdrop, moonFor } from './EclipseBackdrop'
import type { EclipsePalette } from './palette'
import { SUCCESS_MS } from './phase'
import type { EclipseScene } from './scene'

/*
 * jsdom has no WebGL, which is the fallback path for free. The live path is
 * reached by pretending the browser has WebGL2 and replacing the scene module
 * — the component's job is deciding *whether* to start it and what to tell
 * it, and that is what is tested here. The pixels are checked in a browser.
 */

const scene = {
  setPhase: vi.fn(),
  pulse: vi.fn(),
  setMoon: vi.fn(),
  setPointer: vi.fn(),
  dispose: vi.fn(),
} satisfies EclipseScene

const createEclipseScene = vi.fn((..._args: unknown[]): EclipseScene => scene)
vi.mock('./scene', () => ({ createEclipseScene: (...args: unknown[]) => createEclipseScene(...args) }))

const black: [number, number, number] = [0, 0, 0]
const palette = vi.fn((): EclipsePalette | null => ({
  void: black,
  sky: black,
  core: black,
  inner: black,
  corona: black,
  outer: black,
  span: black,
  star: black,
  error: black,
}))
vi.mock('./palette', () => ({ eclipsePalette: () => palette() }))

function withWebGL2() {
  vi.stubGlobal('WebGL2RenderingContext', function WebGL2RenderingContext() {})
}

function withReducedMotion() {
  vi.stubGlobal('matchMedia', (query: string) => ({
    matches: query.includes('reduce'),
    media: query,
    addEventListener() {},
    removeEventListener() {},
  }))
}

function mount(props: Partial<Parameters<typeof EclipseBackdrop>[0]> = {}) {
  const onSettled = vi.fn()
  const moonRef = createRef<HTMLDivElement>()
  const result = render(
    <>
      <div ref={moonRef} />
      <EclipseBackdrop phase="idle" pulse={0} moonRef={moonRef} onSettled={onSettled} {...props} />
    </>,
  )
  const rerender = (next: Partial<Parameters<typeof EclipseBackdrop>[0]>) =>
    result.rerender(
      <>
        <div ref={moonRef} />
        <EclipseBackdrop
          phase="idle"
          pulse={0}
          moonRef={moonRef}
          onSettled={onSettled}
          {...props}
          {...next}
        />
      </>,
    )
  return { ...result, onSettled, rerender }
}

const backdrop = (container: HTMLElement) => container.querySelector('.eclipse') as HTMLElement

beforeEach(() => {
  createEclipseScene.mockClear()
  Object.values(scene).forEach((fn) => fn.mockClear())
})

afterEach(() => {
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

describe('EclipseBackdrop without WebGL', () => {
  it('draws the CSS corona, stays out of the accessibility tree, and never loads three.js', () => {
    const { container } = mount()
    expect(backdrop(container)).toHaveAttribute('data-mode', 'still')
    expect(backdrop(container)).toHaveAttribute('aria-hidden', 'true')
    expect(container.querySelector('canvas')).toBeNull()
    expect(createEclipseScene).not.toHaveBeenCalled()
  })

  it('lets a successful sign-in through at once: there is no animation to wait for', () => {
    const { onSettled, rerender } = mount()
    rerender({ phase: 'success' })
    expect(onSettled).toHaveBeenCalledTimes(1)
  })
})

describe('EclipseBackdrop with WebGL', () => {
  it('starts the scene, animated, and hands it the phase it mounted in', async () => {
    withWebGL2()
    const { container } = mount({ phase: 'focus' })

    await waitFor(() => expect(backdrop(container)).toHaveAttribute('data-mode', 'live'))
    expect(createEclipseScene).toHaveBeenCalledTimes(1)
    expect(createEclipseScene.mock.calls[0][2]).toMatchObject({ animate: true })
    expect(scene.setPhase).toHaveBeenCalledWith('focus')
  })

  it('forwards phases and keystrokes', async () => {
    withWebGL2()
    const { container, rerender } = mount()
    await waitFor(() => expect(backdrop(container)).toHaveAttribute('data-mode', 'live'))

    rerender({ phase: 'submitting' })
    expect(scene.setPhase).toHaveBeenLastCalledWith('submitting')

    rerender({ pulse: 1 })
    rerender({ pulse: 2 })
    expect(scene.pulse).toHaveBeenCalledTimes(2)
  })

  it('holds the navigation until the success sequence has played', async () => {
    withWebGL2()
    const { container, onSettled, rerender } = mount()
    await waitFor(() => expect(backdrop(container)).toHaveAttribute('data-mode', 'live'))

    vi.useFakeTimers()
    rerender({ phase: 'success' })
    expect(onSettled).not.toHaveBeenCalled()
    act(() => vi.advanceTimersByTime(SUCCESS_MS - 1))
    expect(onSettled).not.toHaveBeenCalled()
    act(() => vi.advanceTimersByTime(1))
    expect(onSettled).toHaveBeenCalledTimes(1)
  })

  it('under reduced motion draws one still frame and does not hold the navigation', async () => {
    withWebGL2()
    withReducedMotion()
    const { container, onSettled, rerender } = mount()
    await waitFor(() => expect(backdrop(container)).toHaveAttribute('data-mode', 'live'))
    expect(createEclipseScene.mock.calls[0][2]).toMatchObject({ animate: false })

    rerender({ phase: 'success' })
    expect(onSettled).toHaveBeenCalledTimes(1)
  })

  it('falls back to the CSS corona when the renderer cannot start', async () => {
    withWebGL2()
    createEclipseScene.mockImplementationOnce(() => {
      throw new Error('Error creating WebGL context.')
    })
    const { container } = mount()
    await waitFor(() => expect(backdrop(container)).toHaveAttribute('data-mode', 'still'))
    expect(container.querySelector('canvas')).toBeNull()
  })

  it('falls back when a token is missing rather than drawing off-palette', async () => {
    withWebGL2()
    palette.mockReturnValueOnce(null)
    const { container } = mount()
    await waitFor(() => expect(backdrop(container)).toHaveAttribute('data-mode', 'still'))
    expect(createEclipseScene).not.toHaveBeenCalled()
  })

  it('falls back when the GPU takes the context away', async () => {
    withWebGL2()
    const { container } = mount()
    await waitFor(() => expect(backdrop(container)).toHaveAttribute('data-mode', 'live'))

    const { onLost } = createEclipseScene.mock.calls[0][2] as { onLost: () => void }
    act(() => onLost())
    expect(backdrop(container)).toHaveAttribute('data-mode', 'still')
    expect(scene.dispose).toHaveBeenCalled()
  })

  it('releases the GPU when the page goes', async () => {
    withWebGL2()
    const { container, unmount } = mount()
    await waitFor(() => expect(backdrop(container)).toHaveAttribute('data-mode', 'live'))
    unmount()
    expect(scene.dispose).toHaveBeenCalled()
  })
})

describe('moonFor', () => {
  const card = (x: number, y: number, width: number, height: number) =>
    ({ left: x, top: y, width, height }) as DOMRect

  it('centres on the card and clears its corners on a desktop', () => {
    const moon = moonFor(card(400, 200, 384, 430), 1440, 900)!
    expect(moon.x).toBe(592)
    expect(moon.y).toBe(415)
    expect(moon.r).toBeGreaterThan(Math.hypot(384, 430) / 2)
  })

  it('stays inside a phone rather than swallowing it', () => {
    const moon = moonFor(card(16, 100, 358, 440), 390, 844)!
    expect(moon.r * 2).toBeLessThan(390 * 1.3)
  })

  it('has nothing to say about a card that is not laid out', () => {
    expect(moonFor(card(0, 0, 0, 0), 1440, 900)).toBeNull()
  })
})
