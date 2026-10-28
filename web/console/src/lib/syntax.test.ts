import { describe, expect, it } from 'vitest'

import { tokenize, type Lang } from './syntax'

const kinds = (text: string, lang: Lang) =>
  tokenize(text, lang)
    .filter((t) => t.kind)
    .map((t) => `${t.kind}:${t.text}`)

describe('tokenize', () => {
  it('gives every character back, in order', () => {
    const text = "SELECT * FROM users WHERE id = $1 AND name = 'a -- b' -- trailing\nLIMIT 10"
    for (const lang of ['sql', 'shell', 'log', 'markdown'] as const) {
      expect(tokenize(text, lang).map((t) => t.text).join('')).toBe(text)
    }
  })

  it('colours SQL, keeping a comment marker inside a string a string', () => {
    expect(kinds("select id from t where n = 'a -- b' and x = $1 -- why\nlimit 10", 'sql')).toEqual([
      'keyword:select',
      'keyword:from',
      'keyword:where',
      "string:'a -- b'",
      'keyword:and',
      'variable:$1',
      'comment:-- why',
      'keyword:limit',
      'number:10',
    ])
  })

  it('does not colour a keyword inside an identifier', () => {
    expect(kinds('select order_id from orders', 'sql')).toEqual(['keyword:select', 'keyword:from'])
  })

  it('colours shell flags, variables and comments', () => {
    expect(kinds('curl -s --fail "$URL" ${HOME} # note', 'shell')).toEqual([
      'keyword:-s',
      'keyword:--fail',
      'string:"$URL"',
      'variable:${HOME}',
      'comment:# note',
    ])
  })

  it('colours log levels and code locations', () => {
    expect(kinds('2026-10-28T10:00:00Z ERROR at OrderService.java:142', 'log')).toEqual([
      'comment:2026-10-28T10:00:00Z',
      'error:ERROR',
      'variable:OrderService.java:142',
    ])
  })

  it('colours Markdown headings, bullets and inline code', () => {
    expect(kinds('# Title\n- item `x`\ntext', 'markdown')).toEqual(['heading:# Title', 'keyword:-', 'code:`x`'])
  })

  it('leaves text without a language plain', () => {
    expect(tokenize('select 1')).toEqual([{ text: 'select 1' }])
  })
})
