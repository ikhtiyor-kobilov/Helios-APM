import { describe, expect, it } from 'vitest'

import { filledStatement } from './statement'

describe('filledStatement', () => {
  it('puts each bound value where its ? stood, numbers bare and text quoted', () => {
    expect(
      filledStatement('INSERT INTO shipments (order_id, total, status) VALUES (?, ?, ?)', {
        'db.query.parameter.0': '1042',
        'db.query.parameter.1': '59.90',
        'db.query.parameter.2': "o'neil",
      }),
    ).toBe("INSERT INTO shipments (order_id, total, status) VALUES (1042, 59.90, 'o''neil')")
  })

  it('leaves a ? inside a string literal or quoted name alone', () => {
    expect(
      filledStatement(`SELECT "a?" FROM t WHERE note = 'why?' AND id = ?`, { 'db.query.parameter.0': '7' }),
    ).toBe(`SELECT "a?" FROM t WHERE note = 'why?' AND id = 7`)
  })

  it('returns the template when no values were captured, and reads a value the agent left out as NULL', () => {
    expect(filledStatement('SELECT * FROM t WHERE id = ?', { 'db.sql.table': 't' })).toBe('SELECT * FROM t WHERE id = ?')
    expect(filledStatement('SELECT * FROM t WHERE id = ?', null)).toBe('SELECT * FROM t WHERE id = ?')
    expect(filledStatement('SELECT ? , ?', { 'db.query.parameter.0': '1' })).toBe('SELECT 1 , NULL')
  })
})
