import { describe, expect, it } from 'vitest'

import type { LogLine } from '../lib/api'
import { highlight, linesAsText, rootCauseCandidate, toggleSelection } from './selection'

function line(at: string, severity: number, body = 'x'): LogLine {
  return {
    timestamp: at,
    observed: at,
    trace_id: '',
    span_id: '',
    severity,
    level: severity >= 17 ? 'error' : 'info',
    severity_text: '',
    service: 'svc',
    environment: '',
    scope: '',
    body,
    pattern_hash: '1',
    attributes: null,
  }
}

describe('toggleSelection', () => {
  const keys = ['a', 'b', 'c', 'd']

  it('toggles one line on a plain click', () => {
    const once = toggleSelection(new Set(), keys, 1, false, null)
    expect([...once]).toEqual(['b'])
    expect([...toggleSelection(once, keys, 1, false, 1)]).toEqual([])
  })

  it('takes the whole run on a shift-click', () => {
    expect([...toggleSelection(new Set(['a']), keys, 3, true, 0)].sort()).toEqual(['a', 'b', 'c', 'd'])
    expect([...toggleSelection(new Set(), keys, 0, true, 2)].sort()).toEqual(['a', 'b', 'c'])
  })
})

describe('linesAsText', () => {
  it('writes oldest first', () => {
    const text = linesAsText([line('2026-01-01T00:00:02Z', 9, 'second'), line('2026-01-01T00:00:01Z', 9, 'first')])
    expect(text.split('\n')[0]).toContain('first')
  })
})

describe('highlight', () => {
  it('marks every case-insensitive hit', () => {
    expect(highlight('Card declined, card', 'card')).toEqual([
      { text: 'Card', hit: true },
      { text: ' declined, ', hit: false },
      { text: 'card', hit: true },
    ])
  })
})

describe('rootCauseCandidate', () => {
  it('starts from the earliest error', () => {
    const picked = rootCauseCandidate([
      line('2026-01-01T00:00:03Z', 17, 'late error'),
      line('2026-01-01T00:00:01Z', 9, 'info'),
      line('2026-01-01T00:00:02Z', 17, 'early error'),
    ])
    expect(picked?.body).toBe('early error')
  })
})
