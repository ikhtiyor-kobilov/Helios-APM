import { afterEach, describe, expect, it, vi } from 'vitest'

import { REVEAL_CLASS, prefersReducedMotion, revealOnScroll } from './reveal'

interface Observed {
  callback: IntersectionObserverCallback
  observed: Element[]
  disconnected: boolean
}

function stubObserver(): Observed {
  const state: Observed = { callback: () => {}, observed: [], disconnected: false }

  class FakeObserver {
    constructor(callback: IntersectionObserverCallback) {
      state.callback = callback
    }
    observe(element: Element) {
      state.observed.push(element)
    }
    unobserve(element: Element) {
      state.observed = state.observed.filter((candidate) => candidate !== element)
    }
    disconnect() {
      state.disconnected = true
    }
  }

  vi.stubGlobal('IntersectionObserver', FakeObserver)
  return state
}

function stubReducedMotion(reduce: boolean) {
  vi.stubGlobal(
    'matchMedia',
    vi.fn((query: string) => ({ matches: reduce, media: query })),
  )
}

function fixture(): HTMLElement {
  const root = document.createElement('div')
  root.innerHTML = '<section data-reveal>one</section><section data-reveal>two</section>'
  document.body.append(root)
  return root
}

afterEach(() => {
  vi.unstubAllGlobals()
  document.body.innerHTML = ''
})

describe('scroll reveals', () => {
  it('reveals a section when it comes into view, and only once', () => {
    stubReducedMotion(false)
    const observer = stubObserver()
    const root = fixture()

    revealOnScroll(root)
    const [first, second] = [...root.children]
    expect(observer.observed).toHaveLength(2)
    expect(first!.classList.contains(REVEAL_CLASS)).toBe(false)

    observer.callback(
      [{ target: first!, isIntersecting: true } as IntersectionObserverEntry],
      {} as IntersectionObserver,
    )

    expect(first!.classList.contains(REVEAL_CLASS)).toBe(true)
    expect(second!.classList.contains(REVEAL_CLASS)).toBe(false)
    expect(observer.observed).toEqual([second])
  })

  it('leaves a section alone until it is actually intersecting', () => {
    stubReducedMotion(false)
    const observer = stubObserver()
    const root = fixture()
    revealOnScroll(root)

    observer.callback(
      [{ target: root.children[0]!, isIntersecting: false } as IntersectionObserverEntry],
      {} as IntersectionObserver,
    )

    expect(root.children[0]!.classList.contains(REVEAL_CLASS)).toBe(false)
  })

  it('hands the finished page straight to a reader who asked for less motion', () => {
    stubReducedMotion(true)
    const observer = stubObserver()
    const root = fixture()

    revealOnScroll(root)

    expect([...root.children].every((child) => child.classList.contains(REVEAL_CLASS))).toBe(true)
    expect(observer.observed).toHaveLength(0)
  })

  it('shows everything rather than nothing when the browser has no observer', () => {
    stubReducedMotion(false)
    vi.stubGlobal('IntersectionObserver', undefined)
    const root = fixture()

    revealOnScroll(root)

    expect([...root.children].every((child) => child.classList.contains(REVEAL_CLASS))).toBe(true)
  })

  it('stops observing when it is torn down', () => {
    stubReducedMotion(false)
    const observer = stubObserver()
    const root = fixture()

    revealOnScroll(root)()

    expect(observer.disconnected).toBe(true)
  })
})

describe('prefersReducedMotion', () => {
  it('is false where the query cannot be asked at all', () => {
    vi.stubGlobal('matchMedia', undefined)
    expect(prefersReducedMotion()).toBe(false)
  })
})
