import { act, render, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import type { WarpPalette } from './palette'
import { SUCCESS_MS } from './motion'
import type { WarpScene } from './scene'
import { WarpBackdrop } from './WarpBackdrop'

/*
 * jsdom has no WebGL, which is the fallback path for free. The live path is
 * reached by pretending the browser has WebGL2 and replacing the scene module
 * — the component's job is deciding *whether* to start it and what to tell
 * it, and that is what is tested here. The pixels are checked in a browser.
 */

const scene = {
  setPhase: vi.fn(),
  pulse: vi.fn(),
  setPointer: vi.fn(),
  dispose: vi.fn(),
} satisfies WarpScene

const createWarpScene = vi.fn((..._args: unknown[]): WarpScene => scene)
vi.mock('./scene', () => ({ createWarpScene: (...args: unknown[]) => createWarpScene(...args) }))

const black: [number, number, number] = [0, 0, 0]
const palette = vi.fn((): WarpPalette | null => ({
  void: black,
  deep: black,
  cyan: black,
  violet: black,
  magenta: black,
  gold: black,
  core: black,
  error: black,
}))
vi.mock('./palette', () => ({ warpPalette: () => palette() }))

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

type Props = Parameters<typeof WarpBackdrop>[0]

function mount(props: Partial<Props> = {}) {
  const onSettled = vi.fn()
  const result = render(<WarpBackdrop phase="idle" pulse={0} onSettled={onSettled} {...props} />)
  const rerender = (next: Partial<Props>) =>
    result.rerender(<WarpBackdrop phase="idle" pulse={0} onSettled={onSettled} {...props} {...next} />)
  return { ...result, onSettled, rerender }
}

const backdrop = (container: HTMLElement) => container.querySelector('.warp') as HTMLElement

beforeEach(() => {
  createWarpScene.mockClear()
  Object.values(scene).forEach((fn) => fn.mockClear())
})

afterEach(() => {
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

describe('WarpBackdrop without WebGL', () => {
  it('draws the CSS tunnel, stays out of the accessibility tree, and never loads the scene', () => {
    const { container } = mount()
    expect(backdrop(container)).toHaveAttribute('data-mode', 'still')
    expect(backdrop(container)).toHaveAttribute('aria-hidden', 'true')
    expect(container.querySelector('canvas')).toBeNull()
    expect(createWarpScene).not.toHaveBeenCalled()
  })

  it('lets a successful sign-in through at once: there is no animation to wait for', () => {
    const { onSettled, rerender } = mount()
    rerender({ phase: 'success' })
    expect(onSettled).toHaveBeenCalledTimes(1)
  })
})

describe('WarpBackdrop with WebGL', () => {
  it('starts the scene, animated, and hands it the phase it mounted in', async () => {
    withWebGL2()
    const { container } = mount({ phase: 'focus' })

    await waitFor(() => expect(backdrop(container)).toHaveAttribute('data-mode', 'live'))
    expect(createWarpScene).toHaveBeenCalledTimes(1)
    expect(createWarpScene.mock.calls[0][2]).toMatchObject({ animate: true })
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
    expect(createWarpScene.mock.calls[0][2]).toMatchObject({ animate: false })

    rerender({ phase: 'success' })
    expect(onSettled).toHaveBeenCalledTimes(1)
  })

  it('falls back to the CSS tunnel when the renderer cannot start', async () => {
    withWebGL2()
    createWarpScene.mockImplementationOnce(() => {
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
    expect(createWarpScene).not.toHaveBeenCalled()
  })

  it('falls back when the GPU takes the context away', async () => {
    withWebGL2()
    const { container } = mount()
    await waitFor(() => expect(backdrop(container)).toHaveAttribute('data-mode', 'live'))

    const { onLost } = createWarpScene.mock.calls[0][2] as { onLost: () => void }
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
