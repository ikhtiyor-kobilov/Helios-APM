import { act, render, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import type { GraphPalette } from './palette'
import { SUCCESS_MS } from './motion'
import type { GraphScene } from './scene'
import { GraphBackdrop } from './GraphBackdrop'

/*
 * jsdom has no WebGL, which is the fallback path for free. The live path is
 * reached by pretending the browser has WebGL2 and replacing the scene module
 * — the component's job is deciding *whether* to start it and what to tell
 * it, and that is what is tested here. The pixels are checked in a browser.
 */

const scene = {
  setPhase: vi.fn(),
  setPointer: vi.fn(),
  select: vi.fn(),
  dispose: vi.fn(),
} satisfies GraphScene

const createGraphScene = vi.fn((..._args: unknown[]): GraphScene => scene)
vi.mock('./scene', () => ({ createGraphScene: (...args: unknown[]) => createGraphScene(...args) }))

const black: [number, number, number] = [0, 0, 0]
const palette = vi.fn((): GraphPalette | null => ({
  blue: black,
  cyan: black,
  ice: black,
  gold: black,
  red: black,
  haze: black,
}))
vi.mock('./palette', () => ({ graphPalette: () => palette() }))

function withCores(cores: number) {
  Object.defineProperty(navigator, 'hardwareConcurrency', { value: cores, configurable: true })
}

function withWebGL2() {
  vi.stubGlobal('WebGL2RenderingContext', function WebGL2RenderingContext() {})
  withCores(8)
}

function withReducedMotion() {
  vi.stubGlobal('matchMedia', (query: string) => ({
    matches: query.includes('reduce'),
    media: query,
    addEventListener() {},
    removeEventListener() {},
  }))
}

type Props = Parameters<typeof GraphBackdrop>[0]

function mount(props: Partial<Props> = {}) {
  const onSettled = vi.fn()
  const result = render(<GraphBackdrop phase="idle" onSettled={onSettled} {...props} />)
  const rerender = (next: Partial<Props>) =>
    result.rerender(<GraphBackdrop phase="idle" onSettled={onSettled} {...props} {...next} />)
  return { ...result, onSettled, rerender }
}

const backdrop = (container: HTMLElement) => container.querySelector('.graph') as HTMLElement

beforeEach(() => {
  createGraphScene.mockClear()
  Object.values(scene).forEach((fn) => fn.mockClear())
})

afterEach(() => {
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

describe('GraphBackdrop without WebGL', () => {
  it('draws the CSS picture, stays out of the accessibility tree, and never loads the scene', () => {
    const { container } = mount()
    expect(backdrop(container)).toHaveAttribute('data-mode', 'still')
    expect(backdrop(container)).toHaveAttribute('aria-hidden', 'true')
    expect(container.querySelector('canvas')).toBeNull()
    expect(createGraphScene).not.toHaveBeenCalled()
  })

  it('lets a successful sign-in through at once: there is no animation to wait for', () => {
    const { onSettled, rerender } = mount()
    rerender({ phase: 'success' })
    expect(onSettled).toHaveBeenCalledTimes(1)
  })
})

describe('GraphBackdrop with WebGL', () => {
  it('starts the scene, animated, and hands it the phase it mounted in', async () => {
    withWebGL2()
    const { container } = mount({ phase: 'focus' })

    await waitFor(() => expect(backdrop(container)).toHaveAttribute('data-mode', 'live'))
    expect(createGraphScene).toHaveBeenCalledTimes(1)
    expect(createGraphScene.mock.calls[0][2]).toMatchObject({ animate: true })
    expect(scene.setPhase).toHaveBeenCalledWith('focus')
  })

  it('forwards phases', async () => {
    withWebGL2()
    const { container, rerender } = mount()
    await waitFor(() => expect(backdrop(container)).toHaveAttribute('data-mode', 'live'))

    rerender({ phase: 'submitting' })
    expect(scene.setPhase).toHaveBeenLastCalledWith('submitting')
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
    expect(createGraphScene.mock.calls[0][2]).toMatchObject({ animate: false })

    rerender({ phase: 'success' })
    expect(onSettled).toHaveBeenCalledTimes(1)
  })

  it('falls back to the CSS picture when the renderer cannot start', async () => {
    withWebGL2()
    createGraphScene.mockImplementationOnce(() => {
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
    expect(createGraphScene).not.toHaveBeenCalled()
  })

  it('falls back when the GPU takes the context away', async () => {
    withWebGL2()
    const { container } = mount()
    await waitFor(() => expect(backdrop(container)).toHaveAttribute('data-mode', 'live'))

    const { onLost } = createGraphScene.mock.calls[0][2] as { onLost: () => void }
    act(() => onLost())
    expect(backdrop(container)).toHaveAttribute('data-mode', 'still')
    expect(scene.dispose).toHaveBeenCalled()
  })

  it('gives a two-core machine the CSS picture without trying WebGL', () => {
    withWebGL2()
    withCores(2)
    const { container } = mount()
    expect(backdrop(container)).toHaveAttribute('data-mode', 'still')
    expect(createGraphScene).not.toHaveBeenCalled()
  })

  it('reads the mouse over the picture, and ignores it over the form', async () => {
    withWebGL2()
    const { container } = render(
      <>
        <GraphBackdrop phase="idle" onSettled={() => {}} />
        <div data-graph-ignore="">
          <button type="button">form</button>
        </div>
      </>,
    )
    await waitFor(() => expect(backdrop(container)).toHaveAttribute('data-mode', 'live'))

    const move = (target: EventTarget, x: number) => {
      const event = new MouseEvent('pointermove', { bubbles: true, clientX: x, clientY: 20 })
      Object.defineProperty(event, 'pointerType', { value: 'mouse' })
      target.dispatchEvent(event)
    }
    // `live` is committed before the effect that listens runs; on a busy
    // runner the first move can land in between, so wait for the listener.
    await waitFor(() => {
      move(document.body, 600)
      expect(scene.setPointer).toHaveBeenLastCalledWith(600, 20)
    })
    move(container.querySelector('button')!, 100)
    expect(scene.setPointer).toHaveBeenLastCalledWith(null, 0)

    container.querySelector('button')!.click()
    expect(scene.select).not.toHaveBeenCalled()
    document.body.click()
    expect(scene.select).toHaveBeenCalledTimes(1)
  })

  it('says the picture is an illustration, not the estate', () => {
    const { container } = mount()
    expect(container).toHaveTextContent('Illustration — not live data')
  })

  it('releases the GPU when the page goes', async () => {
    withWebGL2()
    const { container, unmount } = mount()
    await waitFor(() => expect(backdrop(container)).toHaveAttribute('data-mode', 'live'))
    unmount()
    expect(scene.dispose).toHaveBeenCalled()
  })
})
