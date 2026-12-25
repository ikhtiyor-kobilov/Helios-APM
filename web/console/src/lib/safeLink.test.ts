import { describe, expect, it } from 'vitest'
import { pathHere, webAddress } from './safeLink'

describe('webAddress', () => {
  it('keeps a web address as it was written', () => {
    expect(webAddress('https://git.example/mr/7?x=1#note')).toBe('https://git.example/mr/7?x=1#note')
    expect(webAddress('http://ci.internal:8080/job/1')).toBe('http://ci.internal:8080/job/1')
  })

  it('refuses anything a click should not run or guess at', () => {
    for (const raw of ['javascript:alert(1)', ' JavaScript:alert(1)', 'data:text/html,x', '//evil.example', 'mr/7', '']) {
      expect(webAddress(raw), raw).toBeUndefined()
    }
  })
})

describe('pathHere', () => {
  const origin = 'https://sirius.example'

  it('keeps a page of this console with its filters', () => {
    expect(pathHere('/traces?service=checkout#waterfall', origin)).toBe('/traces?service=checkout#waterfall')
  })

  it('sends everything that leaves the site to the front page', () => {
    for (const raw of [null, '', 'https://evil.example', '//evil.example/login', '/\\evil.example', '/\t/evil.example', 'javascript:alert(1)']) {
      expect(pathHere(raw, origin), String(raw)).toBe('/')
    }
  })
})
