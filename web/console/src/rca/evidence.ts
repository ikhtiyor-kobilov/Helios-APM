import type { MetricKind, RCACause, RCAWeights } from '../lib/api'
import { formatDecimal, formatDurationNs, formatPercent, formatRate } from '../lib/format'

/*
 * The arithmetic behind a rank, kept out of the component.
 *
 * The panel's whole claim is that a score can be checked: four terms, each
 * with a weight, each with the number it was computed from, adding up to the
 * total. That claim is only worth making if the breakdown is derived from the
 * same evidence the API sent rather than re-derived by eye, so it is derived
 * here and tested.
 */

/** Renders a value in the unit its metric is measured in. */
export function formatMetricValue(metric: MetricKind, value: number): string {
  switch (metric) {
    case 'latency_p99':
    case 'latency_p50':
      return formatDurationNs(value)
    case 'error_rate':
      return formatPercent(value)
    case 'rate':
      return formatRate(value)
    default:
      return String(value)
  }
}

/** How a metric is named in a sentence, as opposed to on the wire.
 *
 *  Everything in this file composes a sentence out of parts, which is why the
 *  translate function is threaded through it rather than the callers doing the
 *  composing: word order is the thing that differs between languages, and a
 *  phrase assembled in English here cannot be reordered afterwards. */
export function metricLabel(t: Translate, metric: MetricKind): string {
  switch (metric) {
    case 'latency_p99':
    case 'latency_p50':
    case 'error_rate':
    case 'rate':
      return t(`rca.metric.${metric}`)
    default:
      return metric
  }
}

/** What this file needs of `t`. Typed here so the pure module does not import
 *  React to describe it. */
export type Translate = (key: string, params?: Record<string, string | number>) => string

/** How a candidate is named. A call is named by both its ends: that is the
 *  only way an uninstrumented dependency can be named at all. */
export function causeSubject(cause: Pick<RCACause, 'kind' | 'service' | 'operation' | 'client' | 'server'>): string {
  if (cause.kind === 'call') return `${cause.client ?? '?'} → ${cause.server ?? '?'}`
  if (cause.operation) return `${cause.service ?? ''} ${cause.operation}`
  return cause.service ?? ''
}

export type Confidence = 'strong' | 'likely' | 'weak'

/** Buckets a score into words. The number stays on screen beside it; the word
 *  is there so a reader does not have to hold a scale in their head. */
export function confidenceOf(score: number): Confidence {
  if (score >= 0.7) return 'strong'
  if (score >= 0.4) return 'likely'
  return 'weak'
}

export const CONFIDENCE_KEY: Record<Confidence, string> = {
  strong: 'rca.confidence.strong',
  likely: 'rca.confidence.likely',
  weak: 'rca.confidence.weak',
}

export interface EvidenceTerm {
  id: keyof RCAWeights
  label: string
  /** What the term measured, in words. */
  detail: string
  /** The weight this term carries in the total. */
  weight: number
  /** The points it contributed, which is weight × the term's 0..1 value. */
  points: number
  /** points / weight: how much of the term's own budget it earned, for a bar. */
  share: number
}

/** Explains one candidate's score as the four terms that produced it. */
export function evidenceTerms(t: Translate, cause: RCACause, weights: RCAWeights): EvidenceTerm[] {
  const { evidence } = cause
  const term = (
    id: keyof RCAWeights,
    label: string,
    detail: string,
    weight: number,
    points: number,
  ): EvidenceTerm => ({
    id,
    label,
    detail,
    weight,
    points,
    share: weight > 0 ? clamp01(points / weight) : 0,
  })

  return [
    term(
      'correlation',
      t('rca.term.correlation'),
      t('rca.term.correlation.detail', {
        r: formatDecimal(evidence.correlation, 2),
        buckets: evidence.sample_count,
      }),
      weights.correlation,
      evidence.components.correlation,
    ),
    term(
      'contribution',
      t('rca.term.contribution'),
      formatContribution(t, evidence.contribution),
      weights.contribution,
      evidence.components.contribution,
    ),
    term(
      'lead_time',
      t('rca.term.leadTime'),
      evidence.change_point
        ? formatLead(t, evidence.lead_seconds)
        : t('rca.term.leadTime.none'),
      weights.lead_time,
      evidence.components.lead_time,
    ),
    term(
      'change_proximity',
      t('rca.term.changeProximity'),
      cause.change && evidence.change_proximity_seconds !== undefined
        ? t('rca.term.changeProximity.detail', {
            kind: cause.change.kind,
            change: changeLabel(cause.change),
            gap: formatGap(evidence.change_proximity_seconds),
          })
        : t('rca.term.changeProximity.none'),
      weights.change_proximity,
      evidence.components.change_proximity,
    ),
  ]
}

/** `payment@v2.4.1`, or the title when there is no version to name. */
export function changeLabel(change: { service: string; version?: string; title?: string; kind: string }): string {
  if (change.version && change.service) return `${change.service}@${change.version}`
  if (change.title) return change.title
  return `${change.service} ${change.kind}`
}

/** A contribution above one means the candidate moved more than the symptom,
 *  which is possible — a downstream call can be slower than the request that
 *  waited on part of it — and is reported rather than hidden. */
export function formatContribution(t: Translate, fraction: number): string {
  if (!Number.isFinite(fraction)) return '—'
  if (fraction <= 0) return t('rca.contribution.none')
  return t('rca.contribution.some', { percent: Math.round(fraction * 100) })
}

/** Turns a lead in seconds into the direction an operator reads it in. */
export function formatLead(t: Translate, seconds: number): string {
  if (!Number.isFinite(seconds)) return '—'
  if (Math.abs(seconds) < 1) return t('rca.lead.same')
  return seconds > 0
    ? t('rca.lead.earlier', { gap: formatGap(seconds) })
    : t('rca.lead.later', { gap: formatGap(-seconds) })
}

/** Renders a number of seconds the way it is said out loud. */
export function formatGap(seconds: number): string {
  const total = Math.round(Math.abs(seconds))
  if (total < 60) return `${total}s`
  const minutes = Math.floor(total / 60)
  const rest = total % 60
  if (minutes < 60) return rest === 0 ? `${minutes}m` : `${minutes}m ${rest}s`
  const hours = Math.floor(minutes / 60)
  const restMinutes = minutes % 60
  return restMinutes === 0 ? `${hours}h` : `${hours}h ${restMinutes}m`
}

function clamp01(value: number): number {
  if (!Number.isFinite(value)) return 0
  return Math.min(1, Math.max(0, value))
}
