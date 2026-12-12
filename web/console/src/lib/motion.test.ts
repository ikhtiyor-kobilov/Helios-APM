import { afterEach, describe, expect, it, vi } from 'vitest'

import { MOTION_EVENT, prefersReducedMotion, setMotion } from './motion'

afterEach(() => setMotion(undefined))

describe('motion', () => {
  it('is reduced when the account asks, even if the system does not', () => {
    expect(prefersReducedMotion()).toBe(false)
    const heard = vi.fn()
    window.addEventListener(MOTION_EVENT, heard)
    setMotion('reduce')
    expect(prefersReducedMotion()).toBe(true)
    expect(document.documentElement.dataset.motion).toBe('reduce')
    expect(heard).toHaveBeenCalledOnce()
    window.removeEventListener(MOTION_EVENT, heard)
  })
})
