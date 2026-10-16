import { apiPost } from './client'
import type { TimeRangeJSON } from './types'
import type { WindowParams } from './services'

/* --- analytics query language ---------------------------------------------- */

export interface AnalyticsColumn {
  name: string
  kind: 'text' | 'number'
}

export interface AnalyticsResult {
  columns: AnalyticsColumn[]
  /** Text columns hold strings, number columns numbers. */
  rows: (string | number)[][]
  /** More rows matched than the LIMIT. */
  truncated: boolean
}

/** Runs a query over the window's transactions. A query that does not parse
 *  is refused with an ApiError whose `pos` is the byte offset it points at. */
export function runAnalytics(
  query: string,
  window: WindowParams,
  signal?: AbortSignal,
): Promise<{ range: TimeRangeJSON; result: AnalyticsResult }> {
  return apiPost('/analytics/query', { query }, { params: { ...window }, ...(signal ? { signal } : {}) })
}
