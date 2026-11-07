import { describe, expect, it } from 'vitest'

import { sectionOfPage } from './sections'

describe('the section a page is part of', () => {
  it('holds for a page and for what is under it', () => {
    expect(sectionOfPage('/logs')).toBe('logs')
    expect(sectionOfPage('/traces/abc')).toBe('traces')
    expect(sectionOfPage('/transactions/view')).toBe('transactions')
    expect(sectionOfPage('/incidents/4')).toBe('incidents')
    expect(sectionOfPage('/problem')).toBe('errors')
    expect(sectionOfPage('/backends')).toBe('databases')
  })

  it('is none for what every account needs', () => {
    for (const page of ['/', '/applications', '/applications/shop', '/services', '/services/a', '/account', '/admin/users']) {
      expect(sectionOfPage(page), page).toBeUndefined()
    }
  })
})
