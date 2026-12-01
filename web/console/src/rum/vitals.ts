import type { Health } from '../lib/health'
import { formatDecimal, formatDurationNs } from '../lib/format'

/*
 * Core Web Vitals as Google rates them (web.dev/articles/vitals): a page is
 * good at p75 below the first number, poor above the second. The console
 * colours a p75 by the same rule the browser agent rated each measurement by,
 * so a red LCP here is a red LCP in PageSpeed Insights.
 */
export type Vital = 'lcp' | 'inp' | 'cls' | 'fcp' | 'ttfb'

export const VITAL_LIMITS: Record<Vital, [good: number, poor: number]> = {
  lcp: [2500, 4000],
  inp: [200, 500],
  cls: [0.1, 0.25],
  fcp: [1800, 3000],
  ttfb: [800, 1800],
}

export type Rating = 'good' | 'needs-improvement' | 'poor'

export function rate(vital: Vital, value: number | null | undefined): Rating | undefined {
  if (value === null || value === undefined) return undefined
  const [good, poor] = VITAL_LIMITS[vital]
  return value <= good ? 'good' : value <= poor ? 'needs-improvement' : 'poor'
}

export const RATING_HEALTH: Record<Rating, Health> = {
  good: 'ok',
  'needs-improvement': 'warn',
  poor: 'critical',
}

export function vitalTone(vital: Vital, value: number | null | undefined): Health | undefined {
  const r = rate(vital, value)
  return r ? RATING_HEALTH[r] : undefined
}

/** A vital's value in its unit: milliseconds as time, CLS as a plain score. */
export function formatVital(vital: Vital | 'load', value: number | null | undefined): string {
  if (value === null || value === undefined) return '—'
  if (vital === 'cls') return formatDecimal(value, 2)
  return formatMs(value)
}

export function formatMs(ms: number): string {
  return formatDurationNs(ms * 1e6)
}
