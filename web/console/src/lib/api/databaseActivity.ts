import { apiGet } from './client'
import type { TimeRangeJSON } from './types'
import type { WindowParams } from './services'

/* --- a database's own activity --------------------------------------------- */

/** What active sessions waited on; `CPU` is active and waiting on nothing. */
export interface WaitState {
  type: string
  event: string
  samples: number
  share: number
}

/** One statement as pg_stat_statements counts it: totals since its last
 *  reset, not the window's. */
export interface DBQuery {
  query_id: string
  query: string
  calls: number
  total_ms: number
  mean_ms: number
  rows: number
  blocks_read: number
  blocks_hit: number
  /** EXPLAIN (FORMAT JSON), the latest the receiver took. */
  plan?: string
  wait?: WaitState
  last_seen: string
}

export interface DatabaseActivity {
  range: TimeRangeJSON
  /** False when the PostgreSQL receiver sent nothing for this database. */
  collected: boolean
  samples: number
  wait_states: WaitState[]
  queries: DBQuery[]
}

export function getDatabaseActivity(name: string, window: WindowParams, signal?: AbortSignal): Promise<DatabaseActivity> {
  return apiGet<DatabaseActivity>(`/databases/${encodeURIComponent(name)}/activity`, {
    params: { ...window },
    ...(signal ? { signal } : {}),
  })
}
