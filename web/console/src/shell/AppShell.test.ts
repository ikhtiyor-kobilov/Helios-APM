import { describe, expect, it } from 'vitest'

import { usesWindow } from './AppShell'

describe('the window controls', () => {
  it('stand over pages that read a window, and not over the console\'s own', () => {
    expect(usesWindow('/applications')).toBe(true)
    expect(usesWindow('/services/checkout')).toBe(true)
    expect(usesWindow('/report')).toBe(true)
    expect(usesWindow('/admin/registry')).toBe(false)
    expect(usesWindow('/setup')).toBe(false)
    expect(usesWindow('/account')).toBe(false)
    // A prefix of a word is not the page.
    expect(usesWindow('/administrators')).toBe(true)
  })
})
