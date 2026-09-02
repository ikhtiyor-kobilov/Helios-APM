import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { mountHero } from './hero'
import type { Renderer } from './hero'
import { HERO_GRAPH } from './topology'

interface Recorder extends Renderer {
  frames: number
  edgeUploads: number
  disposed: boolean
  lastTime: number
}

function recorder(): Recorder {
  return {
    frames: 0,
    edgeUploads: 0,
    disposed: false,
    lastTime: -1,
    resize() {},
    setEdges() {
      this.edgeUploads++
    },
    draw(_discs, time) {
      this.frames++
      this.lastTime = time
    },
    dispose() {
      this.disposed = true
    },
  }
}

let canvas: HTMLCanvasElement
let labels: HTMLElement

beforeEach(() => {
  canvas = document.createElement('canvas')
  labels = document.createElement('div')
  document.body.append(canvas, labels)
  vi.stubGlobal('matchMedia', vi.fn((query: string) => ({ matches: false, media: query })))
})

afterEach(() => {
  vi.unstubAllGlobals()
  document.body.innerHTML = ''
})

describe('mounting the hero', () => {
  it('marks the canvas as a fallback when the browser has no WebGL2', () => {
    const handle = mountHero(canvas, labels, { createRenderer: () => null })

    expect(handle).toBeNull()
    expect(canvas.dataset.fallback).toBe('true')
    expect(labels.children).toHaveLength(0)
  })

  it('names every node in real text over the canvas', () => {
    mountHero(canvas, labels, { createRenderer: () => recorder() })

    expect(labels.children).toHaveLength(HERO_GRAPH.nodes.length)
    expect([...labels.children].map((child) => child.textContent)).toContain('checkout')
    expect((labels.children[0] as HTMLElement).style.left).not.toBe('')
  })

  it('opens with traffic already in flight rather than an empty graph', () => {
    const gl = recorder()
    let drawn = 0
    gl.draw = (discs) => {
      drawn = discs.length
    }

    mountHero(canvas, labels, { createRenderer: () => gl })

    expect(drawn).toBeGreaterThan(HERO_GRAPH.nodes.length)
  })

  it('draws one still frame and starts no loop when motion is reduced', () => {
    const gl = recorder()
    const raf = vi.fn(() => 1)
    vi.stubGlobal('requestAnimationFrame', raf)

    mountHero(canvas, labels, { createRenderer: () => gl, reducedMotion: true })

    expect(gl.frames).toBe(1)
    expect(raf).not.toHaveBeenCalled()
  })

  it('runs a loop when the hero is on screen, and stops when it leaves', () => {
    const gl = recorder()
    let step: ((now: number) => void) | null = null
    vi.stubGlobal('requestAnimationFrame', (callback: (now: number) => void) => {
      step = callback
      return 7
    })
    const cancel = vi.fn()
    vi.stubGlobal('cancelAnimationFrame', cancel)

    let intersect: ((entries: { isIntersecting: boolean }[]) => void) | null = null
    vi.stubGlobal(
      'IntersectionObserver',
      class {
        constructor(callback: (entries: { isIntersecting: boolean }[]) => void) {
          intersect = callback
        }
        observe() {}
        disconnect() {}
      },
    )

    mountHero(canvas, labels, { createRenderer: () => gl, reducedMotion: false })
    const still = gl.frames

    intersect!([{ isIntersecting: true }])
    step!(1000)
    step!(1016)

    expect(gl.frames).toBeGreaterThan(still + 1)
    expect(gl.lastTime).toBeGreaterThan(0)

    intersect!([{ isIntersecting: false }])
    expect(cancel).toHaveBeenCalledWith(7)
  })

  it('re-lays the graph out when the canvas changes size', () => {
    const gl = recorder()
    let onResize: (() => void) | null = null
    vi.stubGlobal(
      'ResizeObserver',
      class {
        constructor(callback: () => void) {
          onResize = callback
        }
        observe() {}
        disconnect() {}
      },
    )

    mountHero(canvas, labels, { createRenderer: () => gl })
    const uploads = gl.edgeUploads

    onResize!()

    expect(gl.edgeUploads).toBe(uploads + 1)
  })

  it('gives the GPU and the DOM back when it is stopped', () => {
    const gl = recorder()
    const handle = mountHero(canvas, labels, { createRenderer: () => gl })!

    handle.stop()

    expect(gl.disposed).toBe(true)
    expect(labels.children).toHaveLength(0)
  })
})
