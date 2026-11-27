import type { TransactionHotspot } from '../lib/api'

/*
 * What the breakdown of a transaction's time says, in one line: the place that
 * holds most of it, and which side that place is on. Read from the measured
 * row alone: its kind (a client span is time spent waiting on something else),
 * its calls per transaction, its share.
 */

/** Below this share no single place holds most of the time, and naming one
 *  would point at a part of the answer as if it were all of it. */
const READING_SHARE = 0.4

/** The same call this many times in one transaction is a repetition: the
 *  table marks it from the same number. */
export const REPEATED_CALLS = 10

export type HotspotReading = { kind: 'repeated' | 'waiting' | 'own'; row: TransactionHotspot }

export function hotspotReading(rows: TransactionHotspot[]): HotspotReading | null {
  const top = rows.reduce<TransactionHotspot | null>((best, row) => (!best || row.share > best.share ? row : best), null)
  if (!top || top.share < READING_SHARE) return null
  if (top.per_transaction >= REPEATED_CALLS) return { kind: 'repeated', row: top }
  if (top.kind === 'client') return { kind: 'waiting', row: top }
  return { kind: 'own', row: top }
}
