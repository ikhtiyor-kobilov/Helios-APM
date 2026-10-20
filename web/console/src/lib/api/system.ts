import { apiGet } from './client'

/* --- HELIOS's own health (GET /system) ------------------------------------- */

export interface ReadinessResult {
  name: string
  ok: boolean
  latency_ms: number
  error?: string
}

export interface WorkerStatus {
  name: string
  /** Whether this replica held the loop's lock on its last tick. */
  leader: boolean
  runs: number
  failures: number
  last_run?: string
  last_success?: string
  last_duration_ms: number
  last_error?: string
}

export interface RouteSummary {
  route: string
  count: number
  errors: number
  client_errors: number
  mean_ms: number
  max_ms: number
}

export interface PipelineStream {
  instance: string
  stream: string
  at: string
  values: Record<string, number>
}

export interface StorageStats {
  disks: { name: string; path: string; free_bytes: number; total_bytes: number }[]
  active_parts: number
  merges: number
  mutations: number
  tables: { name: string; rows: number; bytes: number; parts: number }[]
  pipeline: PipelineStream[]
}

export interface ControlPlaneStats {
  pool_max: number
  pool_total: number
  pool_acquired: number
  pool_idle: number
  empty_acquires: number
  oldest_transaction_seconds: number
  waiting_locks: number
}

export interface SystemHealth {
  version: string
  started_at: string
  now: string
  ready: ReadinessResult[]
  workers: WorkerStatus[]
  api: { routes: RouteSummary[]; active_streams: number; opened_streams: number }
  /** Each section is absent when this instance does not have it, and replaced
   *  by its _error sentence when it could not be read. */
  storage?: StorageStats
  storage_error?: string
  control_plane?: ControlPlaneStats
  control_plane_error?: string
  notifications?: { recent: number; failed: number; last_failure?: string; last_error?: string }
  notifications_error?: string
}

export function getSystemHealth(signal?: AbortSignal): Promise<SystemHealth> {
  return apiGet<SystemHealth>('/system', signal ? { signal } : {})
}
