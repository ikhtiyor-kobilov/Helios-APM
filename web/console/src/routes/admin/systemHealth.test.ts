import { describe, expect, it } from 'vitest'

import type { ControlPlaneStats, PipelineStream, WorkerStatus } from '../../lib/api'
import { diskHealth, poolHealth, streamHealth, workerState } from './systemHealth'

const worker = (over: Partial<WorkerStatus>): WorkerStatus => ({
  name: 'alert-evaluator', leader: true, runs: 3, failures: 0, last_duration_ms: 10, ...over,
})

describe('workerState', () => {
  it('reads a loop’s last tick', () => {
    expect(workerState(worker({}))).toBe('ok')
    expect(workerState(worker({ last_error: 'timeout' }))).toBe('failing')
    expect(workerState(worker({ leader: false }))).toBe('standby')
    expect(workerState(worker({ runs: 0 }))).toBe('never')
    expect(workerState(worker({ leader: false, runs: 0 }))).toBe('never')
  })
})

describe('streamHealth', () => {
  const now = Date.parse('2026-10-20T12:00:00Z')
  const stream = (values: Record<string, number>, at = '2026-10-20T11:59:30Z'): PipelineStream => ({ instance: 'c1', stream: 'spans', at, values })

  it('is critical on loss, warn under pressure, idle when the collector stopped reporting', () => {
    expect(streamHealth(stream({ 'helios.pipeline.accepted': 9 }), now)).toBe('ok')
    expect(streamHealth(stream({ 'helios.pipeline.dropped': 1 }), now)).toBe('warn')
    expect(streamHealth(stream({ 'helios.pipeline.lost': 1, 'helios.pipeline.dropped': 1 }), now)).toBe('critical')
    expect(streamHealth(stream({ 'helios.pipeline.wal_corrupt': 1 }), now)).toBe('critical')
    expect(streamHealth(stream({ 'helios.pipeline.lost': 1 }, '2026-10-20T11:50:00Z'), now)).toBe('idle')
  })
})

describe('diskHealth and poolHealth', () => {
  it('flag the points past which HELIOS itself is in trouble', () => {
    expect(diskHealth(50, 100)).toBe('ok')
    expect(diskHealth(15, 100)).toBe('warn')
    expect(diskHealth(5, 100)).toBe('critical')
    expect(diskHealth(0, 0)).toBe('idle')

    const pool: ControlPlaneStats = {
      pool_max: 10, pool_total: 4, pool_acquired: 2, pool_idle: 2, empty_acquires: 0, oldest_transaction_seconds: 1, waiting_locks: 0,
    }
    expect(poolHealth(pool)).toBe('ok')
    expect(poolHealth({ ...pool, pool_acquired: 9 })).toBe('warn')
    expect(poolHealth({ ...pool, waiting_locks: 1 })).toBe('warn')
    expect(poolHealth({ ...pool, oldest_transaction_seconds: 600 })).toBe('warn')
  })
})
