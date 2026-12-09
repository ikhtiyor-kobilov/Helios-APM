import type { Alert, Incident } from '../lib/api'
import type { Phrase } from '../i18n/phrase'

/*
 * What is wrong right now, as one ranked list.
 *
 * The overview used to open with four numbers and a table of every service,
 * which answers "what exists" — a question nobody has. The question people
 * arrive with is "is anything broken, and what do I open first", and it is
 * spread across three screens: incidents and alerts.
 *
 * This is the join, and it is pure so that the ordering — the part that is
 * opinion rather than layout — can be tested without rendering anything. The
 * text a row carries is the server's own sentence: an alert's summary and a
 * budget's summary are written where the numbers are, and a second sentence
 * written here would be a second thing to keep true.
 */

export type ConcernKind = 'incident' | 'alert'

export interface Concern {
  /** Stable across refreshes, so React keeps the row rather than remounting it. */
  key: string
  kind: ConcernKind
  severity: 'critical' | 'warning'
  service: string
  /** The name the row is known by: an incident's title, a rule, an objective.
   *  User data — never translated. */
  title: string
  /** One sentence about what is wrong, as the server phrased it. */
  detail: string
  /** `detail` in catalogue form, so the row says it in the reader's language. */
  detailPhrase?: Phrase | null
  href: string
  since?: string
}

export interface ConcernInput {
  incidents: Incident[]
  alerts: Alert[]
  /** The environment the shell is filtered to, if any. */
  env?: string
  /** The shell's query string, kept on every link so a row does not throw away
   *  the window and environment the operator is looking at. */
  search?: string
}

/** How many rows the band shows before it starts counting instead. */
const SHOWN = 5

const KIND_RANK: Record<ConcernKind, number> = { incident: 0, alert: 1 }

export function rankConcerns(input: ConcernInput): { concerns: Concern[]; more: number } {
  const { incidents, alerts, env, search = '' } = input

  // An environment filter narrows to what it names, but a row that names no
  // environment is not evidence that it belongs to another one — hiding it
  // would hide a real problem behind a filter nobody remembers setting.
  const inScope = (rowEnv?: string) => !env || !rowEnv || rowEnv === env

  const open = incidents.filter((i) => i.status === 'open' || i.status === 'acknowledged')
  const coveredByIncident = new Set(open.map((i) => i.fingerprint).filter(Boolean))

  const fromIncidents: Concern[] = open.filter((i) => inScope(i.environment)).map((i) => ({
    key: `incident-${i.id}`,
    kind: 'incident' as const,
    severity: i.severity === 'critical' ? ('critical' as const) : ('warning' as const),
    service: i.service ?? '',
    title: i.title,
    detail: i.summary ?? '',
    detailPhrase: i.summary_phrase,
    href: `/incidents/${i.id}`,
    since: i.started_at,
  }))

  const fromAlerts: Concern[] = alerts
    .filter(
      (a) =>
        a.phase === 'firing' &&
        // Silenced is a decision somebody already made. Repeating it at the
        // top of the page argues with them once a minute.
        !a.silenced &&
        !coveredByIncident.has(a.fingerprint) &&
        inScope(a.environment),
    )
    .map((a) => ({
      key: `alert-${a.fingerprint}`,
      kind: 'alert' as const,
      severity: a.severity === 'critical' ? ('critical' as const) : ('warning' as const),
      service: a.service,
      title: a.rule,
      detail: a.summary,
      detailPhrase: a.summary_phrase,
      // The service page, not the alert list: it is where the RCA, the traces
      // and the deploys are, which is the next thing anybody needs.
      href: a.service ? `/services/${encodeURIComponent(a.service)}${search}` : `/alerts${search}`,
      since: a.firing_since ?? a.since,
    }))

  const all = [...fromIncidents, ...fromAlerts].sort((a, b) => {
    const byKind = KIND_RANK[a.kind] - KIND_RANK[b.kind]
    if (byKind !== 0) return byKind
    if (a.severity !== b.severity) return a.severity === 'critical' ? -1 : 1
    // Newest first: the thing that just started is the thing being asked about.
    return (b.since ?? '').localeCompare(a.since ?? '')
  })

  return { concerns: all.slice(0, SHOWN), more: Math.max(0, all.length - SHOWN) }
}
