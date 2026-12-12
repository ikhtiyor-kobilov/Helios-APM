import { describe, expect, it } from 'vitest'

import type { LogLine } from '../lib/api'
import { tailRate, tailView } from './tail'

const line = (n: number) => ({ timestamp: `2026-12-12T10:00:0${n}Z`, body: `line ${n}`, service: 's', trace_id: '', span_id: '' }) as LogLine

describe('tailView', () => {
  it('shows the stream while running', () => {
    const tailed = [line(1), line(2)]
    expect(tailView(tailed, null)).toEqual({ shown: tailed, waiting: 0 })
  })

  it('holds what was shown when paused and counts what arrived since', () => {
    const frozen = [line(1)]
    expect(tailView([line(1), line(2), line(3)], frozen)).toEqual({ shown: frozen, waiting: 2 })
  })
})

describe('tailRate', () => {
  it('averages the batches of the last ten seconds', () => {
    expect(tailRate([{ at: 0, count: 50 }, { at: 5000, count: 20 }, { at: 9000, count: 10 }], 12_000)).toBe(3)
  })
})
