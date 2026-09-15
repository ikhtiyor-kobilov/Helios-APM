import type { BusinessTransaction, TransactionHealth } from '../lib/api'

/*
 * How a transaction did, call by call.
 *
 * A p95 says where the tail was. It does not say how many people waited, and
 * during an incident that is the number being asked for: "one call in twenty
 * took over a second" is a count of customers, and "p95 is 1.2s" is a
 * statistic about a distribution that has to be argued with before anybody can
 * act on it.
 *
 * The five states come from the API graded against what the transaction itself
 * normally costs — three times its own baseline is slow, five very slow, ten
 * stalled — so a 900ms cache read and a 900ms monthly report are not given the
 * same verdict.
 */

export type TxState = 'normal' | 'slow' | 'very_slow' | 'stalled' | 'failed'

/** Worst last, so a stacked bar reads left to right from what went right to
 *  what did not, and the eye lands on the end of it. */
export const TX_STATES: TxState[] = ['normal', 'slow', 'very_slow', 'stalled', 'failed']

/** The token each state is drawn in. Failed and stalled share the critical hue
 *  on purpose: a call nobody waited for and a call that returned an error cost
 *  the same customer the same order. */
export const TX_STATE_VAR: Record<TxState, string> = {
  normal: 'var(--ok)',
  slow: 'var(--warn)',
  very_slow: 'var(--error)',
  stalled: 'var(--crit)',
  failed: 'var(--crit)',
}

export interface TxSegment {
  state: TxState
  count: number
  /** Of the calls in the window, as a fraction. */
  share: number
}

export function txCount(health: TransactionHealth, state: TxState): number {
  switch (state) {
    case 'normal':
      return health.normal
    case 'slow':
      return health.slow
    case 'very_slow':
      return health.very_slow
    case 'stalled':
      return health.stalled
    case 'failed':
      return health.failed
  }
}

/** The bar, as the states that actually occurred.
 *
 *  Empty states are dropped rather than rendered at zero width: a bar of five
 *  segments where four are invisible is four pieces of markup a screen reader
 *  reads out for no reason. */
export function txSegments(tx: Pick<BusinessTransaction, 'calls' | 'health'>): TxSegment[] {
  const health = tx.health
  if (!health || tx.calls <= 0) return []

  const total = TX_STATES.reduce((sum, state) => sum + txCount(health, state), 0)
  if (total <= 0) return []

  return TX_STATES.map((state) => ({
    state,
    count: txCount(health, state),
    share: txCount(health, state) / total,
  })).filter((segment) => segment.count > 0)
}

/** The state a row is judged by: the worst one that is not a rounding error.
 *
 *  A threshold rather than "any at all", because on ten thousand calls there is
 *  always one stalled call, and a table where every row is red ranks nothing.
 *  One per cent is the smallest share that survives being read aloud as "one in
 *  a hundred of these". */
export const TX_NOTABLE_SHARE = 0.01

export function txVerdict(tx: Pick<BusinessTransaction, 'calls' | 'health'>): TxState | null {
  const segments = txSegments(tx)
  if (segments.length === 0) return null

  for (const state of ['failed', 'stalled', 'very_slow', 'slow'] as TxState[]) {
    const segment = segments.find((candidate) => candidate.state === state)
    if (segment && segment.share >= TX_NOTABLE_SHARE) return state
  }
  return 'normal'
}
