import { describe, expect, it } from 'vitest'

import type { ChangeEvent, ErrorClass } from '../lib/api'
import { fixOutcome, rankProblems } from './rank'

const NOW = Date.parse('2026-11-07T12:00:00Z')
const ago = (minutes: number) => new Date(NOW - minutes * 60_000).toISOString()

const row = (over: Partial<ErrorClass>): ErrorClass => ({
  service: 'orders',
  operation: 'GET /x',
  type: 'Boom',
  message: 'boom',
  occurrences: 1,
  first_seen: ago(60),
  last_seen: ago(1),
  sample_trace: '',
  ...over,
})

describe('ranking problems', () => {
  it('puts the most frequent first', () => {
    const ranked = rankProblems([row({ type: 'A', occurrences: 2 }), row({ type: 'B', occurrences: 9 })], NOW)
    expect(ranked.map((p) => p.row.type)).toEqual(['B', 'A'])
  })

  it('puts what is still happening over what has stopped, whatever the count', () => {
    const ranked = rankProblems([row({ type: 'old', occurrences: 900, last_seen: ago(30) }), row({ type: 'now', occurrences: 3 })], NOW)
    expect(ranked.map((p) => p.row.type)).toEqual(['now', 'old'])
    expect(ranked[0]!.live).toBe(true)
    expect(ranked[1]!.live).toBe(false)
  })

  it('counts a symptom toward its cause rather than as a problem of its own', () => {
    const cause = row({ service: 'payments', type: 'Timeout', message: 'slow', occurrences: 10 })
    const symptom = row({
      service: 'gateway',
      type: 'Bad',
      occurrences: 40,
      caused_by: { service: 'payments', type: 'Timeout', message: 'slow', share: 0.9 },
    })
    const other = row({ type: 'Other', occurrences: 20 })
    const ranked = rankProblems([other, symptom, cause], NOW)
    expect(ranked.map((p) => p.row.type)).toEqual(['Timeout', 'Other'])
    expect(ranked[0]!.symptoms).toBe(40)
    expect(ranked[0]!.harm).toBe(50)
  })
})

describe('one failure on many endpoints', () => {
  it('is one problem, and its symptoms are counted once', () => {
    const on = (operation: string, occurrences: number) => row({ operation, occurrences, type: 'Refused', message: 'too many clients' })
    const symptom = row({
      service: 'gateway',
      type: 'Bad',
      occurrences: 100,
      caused_by: { service: 'orders', type: 'Refused', message: 'too many clients', share: 0.9 },
    })
    const ranked = rankProblems([on('GET /a', 5), on('GET /b', 7), symptom], NOW)
    expect(ranked).toHaveLength(1)
    expect(ranked[0]!.operations).toEqual(['GET /b', 'GET /a'])
    expect(ranked[0]!.occurrences).toBe(12)
    expect(ranked[0]!.symptoms).toBe(100)
    expect(ranked[0]!.harm).toBe(112)
  })

  it('is live if it is still happening on any of them', () => {
    const ranked = rankProblems([row({ operation: 'a', last_seen: ago(30) }), row({ operation: 'b', last_seen: ago(1) })], NOW)
    expect(ranked[0]!.live).toBe(true)
  })
})

describe('whether a deploy fixed it', () => {
  const deploy = (minutes: number, over: Partial<ChangeEvent> = {}): ChangeEvent => ({
    id: minutes,
    kind: 'deploy',
    service: 'orders',
    environment: 'production',
    occurred_at: ago(minutes),
    ...over,
  })

  it('says nothing with no deploy since the problem began', () => {
    expect(fixOutcome(row({}), [deploy(120), deploy(5, { kind: 'config' })], NOW)).toBeNull()
  })

  it('says it held when the failure has not come back since', () => {
    const outcome = fixOutcome(row({ last_seen: ago(20) }), [deploy(15)], NOW)
    expect(outcome?.state).toBe('held')
  })

  it('says it did not when the failure happened after the build went out', () => {
    expect(fixOutcome(row({ last_seen: ago(1) }), [deploy(15)], NOW)?.state).toBe('persisted')
  })

  it('does not call it held in the first minutes after the deploy', () => {
    expect(fixOutcome(row({ last_seen: ago(4) }), [deploy(2)], NOW)?.state).toBe('watching')
  })

  it('judges the newest deploy', () => {
    const outcome = fixOutcome(row({ last_seen: ago(20) }), [deploy(30), deploy(10)], NOW)
    expect(outcome?.deploy.id).toBe(10)
    expect(outcome?.state).toBe('held')
  })
})
