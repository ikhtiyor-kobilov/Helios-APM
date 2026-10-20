import { afterEach, describe, expect, it } from 'vitest'

import { readRecent, rememberRecent } from './recent'

afterEach(() => window.localStorage.clear())

describe('recent pages', () => {
  it('keeps the newest first, each page once, at most six', () => {
    for (const path of ['/a', '/b', '/c', '/d', '/e', '/f', '/g']) rememberRecent({ path, label: path, literal: true })
    rememberRecent({ path: '/c', label: '/c', literal: true })
    expect(readRecent().map((p) => p.path)).toEqual(['/c', '/g', '/f', '/e', '/d', '/b'])
  })

  it('survives storage that holds nonsense', () => {
    window.localStorage.setItem('helios.recent', '{"not":"a list"}')
    expect(readRecent()).toEqual([])
    window.localStorage.setItem('helios.recent', 'not json')
    expect(readRecent()).toEqual([])
  })
})
