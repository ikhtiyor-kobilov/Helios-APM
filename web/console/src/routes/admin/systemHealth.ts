import type { ControlPlaneStats, PipelineStream, WorkerStatus } from '../../lib/api'
import type { Health } from '../../lib/health'

/*
 * The judgments the system health page draws, kept apart from the page so the
 * thresholds are in one place and tested.
 *
 * Each threshold is the point past which the number is a problem for HELIOS
 * itself, not a statistic: a disk under a tenth free is a ClickHouse that is
 * about to refuse inserts, a pool nine-tenths acquired is requests about to
 * queue for a connection.
 */

export type WorkerState = 'ok' | 'failing' | 'standby' | 'never'

export function workerState(worker: WorkerStatus): WorkerState {
  if (!worker.leader) return worker.runs === 0 ? 'never' : 'standby'
  if (worker.runs === 0) return 'never'
  return worker.last_error ? 'failing' : 'ok'
}

export const WORKER_HEALTH: Record<WorkerState, Health> = {
  ok: 'ok',
  failing: 'critical',
  standby: 'idle',
  never: 'idle',
}

/** The collector reports every thirty seconds; four missed reports is a
 *  collector that is not reporting. */
const STREAM_STALE_MS = 2 * 60 * 1000

export function streamStale(stream: PipelineStream, now: number): boolean {
  return now - Date.parse(stream.at) > STREAM_STALE_MS
}

/** Lost records and a WAL segment cut short at a bad checksum are gone;
 *  dropped and flush failures are the pipeline under pressure; anything else
 *  is a pipeline doing its job. */
export function streamHealth(stream: PipelineStream, now: number): Health {
  if (streamStale(stream, now)) return 'idle'
  const v = stream.values
  if ((v['helios.pipeline.lost'] ?? 0) > 0 || (v['helios.pipeline.wal_corrupt'] ?? 0) > 0) return 'critical'
  if ((v['helios.pipeline.dropped'] ?? 0) > 0 || (v['helios.pipeline.flush_failures'] ?? 0) > 0) return 'warn'
  return 'ok'
}

export function diskHealth(free: number, total: number): Health {
  if (total <= 0) return 'idle'
  const share = free / total
  return share < 0.1 ? 'critical' : share < 0.2 ? 'warn' : 'ok'
}

/** Five minutes is far past any transaction HELIOS itself opens. */
const LONG_TRANSACTION_SECONDS = 300

export function poolHealth(stats: ControlPlaneStats): Health {
  if (stats.waiting_locks > 0 || stats.oldest_transaction_seconds >= LONG_TRANSACTION_SECONDS) return 'warn'
  if (stats.pool_max > 0 && stats.pool_acquired / stats.pool_max >= 0.9) return 'warn'
  return 'ok'
}
