import type { Alert, Anomaly, ChangeEvent, Incident } from '../lib/api'
import type { Phrase } from '../i18n/phrase'

/*
 * One stream of everything that happened.
 *
 * A classic APM's Events view is the page an operator opens first after a page
 * goes off: what fired, what shipped, what was declared and what looked
 * strange, in the order it happened, on one list. HELIOS already records all
 * four; they lived on four pages. This turns them into one shape so the page
 * can sort, filter and count them without knowing where each came from.
 */

export type EventType = 'deploy' | 'change' | 'alert' | 'incident' | 'anomaly'
export type EventLevel = 'critical' | 'warning' | 'info'

export const EVENT_TYPES: EventType[] = ['alert', 'incident', 'anomaly', 'deploy', 'change']

export interface StreamEvent {
  /** Unique across sources: a source prefix and that source's own id. */
  id: string
  at: number
  type: EventType
  level: EventLevel
  service: string
  title: string
  detail: string
  /** `detail` in catalogue form, where the server sent one. */
  detailPhrase?: Phrase | null
  /** Where the event is investigated, as a path. */
  href: string
  /** For an anomaly, the numbers its sentence is made from, so the page can
   *  say it in the reader's language and units instead of the server's. */
  measure?: { metric: string; current: number; baseline: number }
}

export interface EventSources {
  changes?: ChangeEvent[] | null
  alerts?: Alert[] | null
  incidents?: Incident[] | null
  anomalies?: Anomaly[] | null
}

const DEPLOY_KINDS = new Set(['deploy', 'rollback'])

function anomalyLevel(severity: Anomaly['severity']): EventLevel {
  if (severity === 'critical' || severity === 'high') return 'critical'
  if (severity === 'medium') return 'warning'
  return 'info'
}

function servicePath(service: string): string {
  return service ? `/services/${encodeURIComponent(service)}` : '/'
}

/**
 * Builds the stream for a window: every event from every source that falls
 * inside [from, to), newest first. A source that failed to load is simply
 * absent; the page says which ones, not this function.
 */
export function buildEvents(sources: EventSources, from: number, to: number): StreamEvent[] {
  const out: StreamEvent[] = []
  const inside = (at: number) => Number.isFinite(at) && at >= from && at < to

  for (const change of sources.changes ?? []) {
    const at = Date.parse(change.occurred_at)
    if (!inside(at)) continue
    const deploy = DEPLOY_KINDS.has(change.kind)
    const version = change.version
      ? change.previous_version
        ? `${change.previous_version} → ${change.version}`
        : change.version
      : ''
    out.push({
      id: `change:${change.id}`,
      at,
      type: deploy ? 'deploy' : 'change',
      level: change.kind === 'rollback' ? 'warning' : 'info',
      service: change.service,
      title: change.title || [change.kind, version].filter(Boolean).join(' '),
      detail: [change.author, change.source].filter(Boolean).join(' · '),
      href: `/changes?service=${encodeURIComponent(change.service)}`,
    })
  }

  for (const alert of sources.alerts ?? []) {
    const at = Date.parse(alert.firing_since ?? alert.since)
    if (!inside(at)) continue
    out.push({
      id: `alert:${alert.fingerprint}:${at}`,
      at,
      type: 'alert',
      level: alert.phase === 'resolved' ? 'info' : alert.severity === 'critical' ? 'critical' : alert.severity === 'warning' ? 'warning' : 'info',
      service: alert.service,
      title: alert.rule,
      detail: alert.summary,
      detailPhrase: alert.summary_phrase,
      href: '/alerts',
    })
  }

  for (const incident of sources.incidents ?? []) {
    const at = Date.parse(incident.started_at)
    if (!inside(at)) continue
    out.push({
      id: `incident:${incident.id}`,
      at,
      type: 'incident',
      level: incident.severity === 'critical' ? 'critical' : incident.severity === 'warning' ? 'warning' : 'info',
      service: incident.service ?? '',
      title: incident.title,
      detail: incident.summary ?? '',
      detailPhrase: incident.summary_phrase,
      href: `/incidents/${incident.id}`,
    })
  }

  for (const anomaly of sources.anomalies ?? []) {
    const at = Date.parse(anomaly.timestamp)
    if (!inside(at)) continue
    out.push({
      id: `anomaly:${anomaly.subject}:${anomaly.metric}:${at}`,
      at,
      type: 'anomaly',
      level: anomalyLevel(anomaly.severity),
      service: anomaly.service ?? '',
      title: anomaly.summary,
      detail: anomaly.detector,
      href: servicePath(anomaly.service ?? ''),
      measure: { metric: anomaly.metric, current: anomaly.current, baseline: anomaly.baseline },
    })
  }

  return out.sort((a, b) => b.at - a.at || a.id.localeCompare(b.id))
}

/** Counts per type, for the filter chips. */
export function countByType(events: StreamEvent[]): Record<EventType, number> {
  const counts: Record<EventType, number> = { deploy: 0, change: 0, alert: 0, incident: 0, anomaly: 0 }
  for (const event of events) counts[event.type] += 1
  return counts
}

export interface DensityBucket {
  from: number
  critical: number
  warning: number
  info: number
}

/**
 * Splits the window into equal buckets and counts each level in each: the
 * strip above the list, which shows where in the window things clustered
 * before anybody reads a row.
 */
export function density(events: StreamEvent[], from: number, to: number, buckets = 60): DensityBucket[] {
  const span = Math.max(1, to - from)
  const width = span / buckets
  const out: DensityBucket[] = Array.from({ length: buckets }, (_, index) => ({
    from: from + index * width,
    critical: 0,
    warning: 0,
    info: 0,
  }))
  for (const event of events) {
    const index = Math.min(buckets - 1, Math.max(0, Math.floor((event.at - from) / width)))
    out[index]![event.level] += 1
  }
  return out
}

/** The events an application owns: its services', and the ones naming no
 *  service at all — a global change, an incident not pinned to one tier —
 *  which belong to every application as much as to none. Null members is no
 *  application selected: the whole stream. */
export function inApplication(events: StreamEvent[], members: readonly string[] | null): StreamEvent[] {
  if (!members) return events
  return events.filter((event) => !event.service || members.includes(event.service))
}
