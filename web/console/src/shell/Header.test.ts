import { describe, expect, it } from 'vitest'

import { sectionOf } from './Header'

describe('the header tabs', () => {
  it('marks the section the page belongs to', () => {
    expect(sectionOf('/traces/abc', '')).toBe('analytics')
    expect(sectionOf('/admin/users', '')).toBe('settings')
    expect(sectionOf('/services/checkout', '')).toBe('applications')
    // Inside an application, every page is that application's.
    expect(sectionOf('/traces', 'shop')).toBe('applications')
  })
})
