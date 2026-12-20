import { describe, expect, it } from 'vitest'

import { csvCell, toCsv } from './csv'

describe('csv', () => {
  it('quotes what has to be quoted and defuses formulas', () => {
    expect(csvCell('O"Neil, Ada')).toBe('"O""Neil, Ada"')
    expect(csvCell('=HYPERLINK("x")')).toBe('"\'=HYPERLINK(""x"")"')
    expect(csvCell(null)).toBe('')
    expect(csvCell(42)).toBe('42')
  })

  it('joins rows with CRLF and ends with one', () => {
    expect(toCsv([['a', 'b'], [1, 2]])).toBe('a,b\r\n1,2\r\n')
  })
})
