/*
 * The window every query is asked over.
 *
 * A range is stored as a preset id rather than a pair of instants: the console
 * polls, and a fixed pair would make every refresh re-ask about the same
 * seconds while the incident moves on. Resolving to instants happens per
 * request, from the clock, so "last 15 minutes" keeps meaning that.
 */

export interface RangePreset {
  id: string
  label: string
  /** Width of the window in seconds. */
  seconds: number
  /** Bucket width for a RED series over this window, as the API's `step`. */
  step: string
}

export const RANGE_PRESETS: readonly RangePreset[] = [
  { id: '5m', label: 'Last 5 minutes', seconds: 5 * 60, step: '10s' },
  { id: '15m', label: 'Last 15 minutes', seconds: 15 * 60, step: '30s' },
  { id: '1h', label: 'Last hour', seconds: 60 * 60, step: '1m' },
  { id: '6h', label: 'Last 6 hours', seconds: 6 * 60 * 60, step: '5m' },
  { id: '24h', label: 'Last 24 hours', seconds: 24 * 60 * 60, step: '15m' },
  { id: '7d', label: 'Last 7 days', seconds: 7 * 24 * 60 * 60, step: '1h' },
]

export const DEFAULT_RANGE_ID = '15m'

export function rangeById(id: string | null | undefined): RangePreset {
  const found = RANGE_PRESETS.find((preset) => preset.id === id)
  // An unknown id in a shared URL should still open the console.
  return found ?? RANGE_PRESETS.find((p) => p.id === DEFAULT_RANGE_ID)!
}

export interface ResolvedRange {
  from: string
  to: string
}

/** Turns a preset into the RFC 3339 pair the API takes. */
export function resolveRange(preset: RangePreset, now: Date = new Date()): ResolvedRange {
  const to = new Date(Math.floor(now.getTime() / 1000) * 1000)
  const from = new Date(to.getTime() - preset.seconds * 1000)
  return { from: from.toISOString(), to: to.toISOString() }
}

/** Refresh intervals offered in the top bar, in milliseconds. Zero is off. */
export interface RefreshOption {
  id: string
  label: string
  ms: number
}

export const REFRESH_OPTIONS: readonly RefreshOption[] = [
  { id: 'off', label: 'Off', ms: 0 },
  { id: '10s', label: '10s', ms: 10_000 },
  { id: '30s', label: '30s', ms: 30_000 },
  { id: '60s', label: '1m', ms: 60_000 },
]

export const DEFAULT_REFRESH_ID = '30s'

export function refreshById(id: string | null | undefined): RefreshOption {
  return (
    REFRESH_OPTIONS.find((option) => option.id === id) ??
    REFRESH_OPTIONS.find((option) => option.id === DEFAULT_REFRESH_ID)!
  )
}
