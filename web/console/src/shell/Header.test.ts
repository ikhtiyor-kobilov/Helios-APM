import { describe, expect, it } from 'vitest'

import { sectionOf } from './Header'

describe('the header tabs', () => {
  it('marks the section the page belongs to', () => {
    expect(sectionOf('/traces/abc', '')).toBe('analytics')
    expect(sectionOf('/admin/users', '')).toBe('settings')
    // The account is not a page about the applications, and its tab must not
    // light up as if it were.
    expect(sectionOf('/account', '')).toBe('settings')
    expect(sectionOf('/glossary', '')).toBe('settings')
    expect(sectionOf('/whats-new', '')).toBe('settings')
    expect(sectionOf('/services/checkout', '')).toBe('applications')
    // Inside an application, every page is that application's.
    expect(sectionOf('/traces', 'shop')).toBe('applications')
  })
})
