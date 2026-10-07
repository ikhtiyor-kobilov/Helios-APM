import { describe, expect, it } from 'vitest'

import {
  HOTSPOT_WEIGHTS,
  failureRate,
  groupBlame,
  groupDiagnoses,
  locationLabel,
  measurementText,
  panelState,
  proofFor,
  scoreBars,
  shortPath,
  sourceLink,
} from './code'
import type { CodeAnalysis, CodeDiagnosis, CodeHotspot, Repository } from '../lib/api'

function hotspot(overrides: Partial<CodeHotspot> = {}): CodeHotspot {
  return {
    file: 'internal/pay/client.go',
    line: 184,
    function: 'Charge',
    errors: 18392,
    executions: 81292,
    latency_ns: 9e11,
    hotspot_score: 88,
    runtime_error_score: 36,
    latency_score: 20,
    frequency_score: 12,
    change_score: 20,
    grade: '🔥',
    explanation: '76% of the measured errors',
    ...overrides,
  }
}

function diagnosis(overrides: Partial<CodeDiagnosis> = {}): CodeDiagnosis {
  return {
    file: 'internal/pay/client.go',
    line: 184,
    confidence: 'high',
    score: 90,
    changed_in_deployment: false,
    evidence: [],
    summary: '',
    ...overrides,
  }
}

const repository: Repository = {
  id: 1,
  name: 'orders',
  provider: 'github',
  url: 'https://github.com/acme/orders.git',
  project_identifier: 'acme/orders',
  default_branch: 'main',
  local_path: '/srv/repos/orders',
  services: ['orders-api'],
  indexing_status: 'ready',
  indexed_commit: 'abc123',
}

describe('groupDiagnoses', () => {
  it('separates what the runtime confirms from what only a rule claims', () => {
    const groups = groupDiagnoses([
      diagnosis({ line: 10, score: 20 }),
      diagnosis({ line: 184, score: 90, runtime: hotspot(), static: [{} as never] }),
      diagnosis({ line: 42, score: 50, runtime: hotspot({ line: 42 }) }),
    ])
    expect(groups.map((g) => g.id)).toEqual(['confirmed', 'measured', 'static'])
    expect(groups[0].diagnoses[0].line).toBe(184)
    expect(groups[1].diagnoses[0].line).toBe(42)
    expect(groups[2].diagnoses[0].line).toBe(10)
  })

  it('drops empty groups rather than showing three headings over one row', () => {
    const groups = groupDiagnoses([diagnosis({ runtime: hotspot() })])
    expect(groups).toHaveLength(1)
    expect(groups[0].id).toBe('measured')
  })

  it('survives a null list, which is what the API sends for none', () => {
    expect(groupDiagnoses(null)).toEqual([])
  })
})

describe('proofFor', () => {
  const proof = {
    file: 'internal/pay/client.go',
    line: 184,
    measurements: [],
    failure_rate: 22.6,
    conclusion: 'the dependency p99 exceeds the local timeout',
    proven: true,
  }

  it('matches a proof to its line', () => {
    expect(proofFor([proof], { file: 'internal/pay/client.go', line: 184 })).toBe(proof)
  })

  it('falls back to a file-level proof, which is what a proof with no line is', () => {
    const fileLevel = { ...proof, line: 0 }
    expect(proofFor([fileLevel], { file: 'internal/pay/client.go', line: 184 })).toBe(fileLevel)
  })

  it('returns nothing rather than the wrong file', () => {
    expect(proofFor([proof], { file: 'internal/api/routes.go', line: 184 })).toBeUndefined()
  })
})

describe('scoreBars', () => {
  it('carries the engine weights so a bar can be drawn to scale', () => {
    const bars = scoreBars(hotspot())
    expect(bars.map((b) => b.weight)).toEqual([
      HOTSPOT_WEIGHTS.error,
      HOTSPOT_WEIGHTS.latency,
      HOTSPOT_WEIGHTS.frequency,
      HOTSPOT_WEIGHTS.change,
    ])
    // The terms have to add up to the score beside them, or the bars are
    // decoration rather than the arithmetic.
    const total = bars.reduce((sum, bar) => sum + bar.earned, 0)
    expect(total).toBeCloseTo(hotspot().hotspot_score, 5)
  })
})

describe('failureRate', () => {
  it('is null when nothing ran there, which is not the same as no failures', () => {
    expect(failureRate(hotspot({ executions: 0, errors: 0 }))).toBeNull()
    expect(failureRate(hotspot({ executions: 100, errors: 0 }))).toBe(0)
  })

  it('is a share of executions', () => {
    expect(failureRate(hotspot({ executions: 200, errors: 50 }))).toBe(25)
  })
})

describe('measurementText', () => {
  it('renders evidence exactly, with its unit', () => {
    expect(measurementText({ label: 'executions', value: 81292 })).toBe('81,292')
    expect(measurementText({ label: 'dependency p99', value: 4100, unit: 'ms' })).toBe('4,100 ms')
    expect(measurementText({ label: 'failure rate', value: 22.63, unit: '%' })).toBe('22.6 %')
  })
})

describe('locations', () => {
  it('labels a location the way an editor takes it', () => {
    expect(locationLabel({ file: 'internal/pay/client.go', line: 184 })).toBe(
      'internal/pay/client.go:184',
    )
    expect(locationLabel({ file: 'internal/pay/client.go' })).toBe('internal/pay/client.go')
  })

  it('shortens to two segments, never to the basename alone', () => {
    expect(shortPath('a/b/c/d/client.go')).toBe('…/d/client.go')
    expect(shortPath('pay/client.go')).toBe('pay/client.go')
  })
})

describe('sourceLink', () => {
  it('points at the indexed commit, not the branch', () => {
    expect(sourceLink(repository, { file: 'internal/pay/client.go', line: 184 })).toBe(
      'https://github.com/acme/orders/blob/abc123/internal/pay/client.go#L184',
    )
  })

  it('speaks each provider’s own path shape', () => {
    expect(sourceLink({ ...repository, provider: 'gitlab' }, { file: 'a.go', line: 2 })).toBe(
      'https://github.com/acme/orders/-/blob/abc123/a.go#L2',
    )
    expect(sourceLink({ ...repository, provider: 'gitlab_self_managed' }, { file: 'a.go', line: 2 })).toBe(
      'https://github.com/acme/orders/-/blob/abc123/a.go#L2',
    )
  })

  it('has nothing to link to for a local clone or an unindexed repository', () => {
    expect(sourceLink({ ...repository, provider: 'local' }, { file: 'a.go' })).toBeNull()
    expect(sourceLink({ ...repository, indexed_commit: '' }, { file: 'a.go' })).toBeNull()
    expect(sourceLink(null, { file: 'a.go' })).toBeNull()
  })
})

describe('groupBlame', () => {
  it('folds consecutive lines from one commit', () => {
    const groups = groupBlame([
      { line: 1, sha: 'a', author: 'Ada', when: '2026-09-01T00:00:00Z' },
      { line: 2, sha: 'a', author: 'Ada', when: '2026-09-01T00:00:00Z' },
      { line: 3, sha: 'b', author: 'Lin', when: '2026-09-02T00:00:00Z' },
      { line: 4, sha: 'a', author: 'Ada', when: '2026-09-01T00:00:00Z' },
    ])
    expect(groups.map((g) => g.sha)).toEqual(['a', 'b', 'a'])
    expect(groups[0].lines).toHaveLength(2)
  })
})

describe('panelState', () => {
  const analysis: CodeAnalysis = {
    repository,
    service: 'orders-api',
    from: '2026-09-06T10:00:00Z',
    to: '2026-09-06T11:00:00Z',
    hotspots: [hotspot()],
    diagnoses: [diagnosis({ runtime: hotspot() })],
  }

  it('tells the three ways there is nothing to show apart', () => {
    expect(panelState({ loading: true }).kind).toBe('loading')
    expect(panelState({ loading: false, status: 404 }).kind).toBe('unmapped')
    expect(panelState({ loading: false, status: 503 }).kind).toBe('unmeasurable')
    expect(panelState({ loading: false, analysis: { ...analysis, hotspots: [], diagnoses: [] } }).kind).toBe(
      'empty',
    )
    expect(panelState({ loading: false, analysis }).kind).toBe('ready')
  })

  it('is still empty, not a crash, when the response names no repository', () => {
    const state = panelState({
      loading: false,
      analysis: { ...analysis, repository: undefined as never, hotspots: [], diagnoses: [] },
    })
    expect(state).toEqual({ kind: 'empty' })
  })
})
