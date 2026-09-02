import type { MetricKind, RCACause, RCAWeights } from '../lib/api'
import { formatDurationNs, formatPercent, formatRate } from '../lib/format'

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

/** How a metric is named in a sentence, as opposed to on the wire. */
export function metricLabel(metric: MetricKind): string {
  switch (metric) {
    case 'latency_p99':
      return 'p99 latency'
    case 'latency_p50':
      return 'p50 latency'
    case 'error_rate':
      return 'error rate'
    case 'rate':
      return 'throughput'
    default:
      return metric
  }
}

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

export const CONFIDENCE_LABEL: Record<Confidence, string> = {
  strong: 'strong evidence',
  likely: 'likely',
  weak: 'weak evidence',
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
export function evidenceTerms(cause: RCACause, weights: RCAWeights): EvidenceTerm[] {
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
      'Moved together',
      `r = ${evidence.correlation.toFixed(2)} over ${evidence.sample_count} buckets`,
      weights.correlation,
      evidence.components.correlation,
    ),
    term(
      'contribution',
      'Explains the change',
      formatContribution(evidence.contribution),
      weights.contribution,
      evidence.components.contribution,
    ),
    term(
      'lead_time',
      'Moved first',
      evidence.change_point ? formatLead(evidence.lead_seconds) : 'no regime shift of its own',
      weights.lead_time,
      evidence.components.lead_time,
    ),
    term(
      'change_proximity',
      'Something changed',
      cause.change && evidence.change_proximity_seconds !== undefined
        ? `${cause.change.kind} ${changeLabel(cause.change)} ${formatGap(evidence.change_proximity_seconds)} away`
        : 'no change logged nearby',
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
export function formatContribution(fraction: number): string {
  if (!Number.isFinite(fraction)) return '—'
  if (fraction <= 0) return 'none of the change'
  if (fraction > 1) return `${Math.round(fraction * 100)}% of the change`
  return `${Math.round(fraction * 100)}% of the change`
}

/** Turns a lead in seconds into the direction an operator reads it in. */
export function formatLead(seconds: number): string {
  if (!Number.isFinite(seconds)) return '—'
  if (Math.abs(seconds) < 1) return 'in the same bucket'
  return seconds > 0 ? `${formatGap(seconds)} earlier` : `${formatGap(-seconds)} later`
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
