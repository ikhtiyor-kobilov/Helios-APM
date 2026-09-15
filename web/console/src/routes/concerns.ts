import type { Alert, Incident, SLO } from '../lib/api'

/*
 * What is wrong right now, as one ranked list.
 *
 * The overview used to open with four numbers and a table of every service,
 * which answers "what exists" — a question nobody has. The question people
 * arrive with is "is anything broken, and what do I open first", and it is
 * spread across three screens: incidents, alerts and error budgets.
 *
 * This is the join, and it is pure so that the ordering — the part that is
 * opinion rather than layout — can be tested without rendering anything. The
 * text a row carries is the server's own sentence: an alert's summary and a
 * budget's summary are written where the numbers are, and a second sentence
 * written here would be a second thing to keep true.
 */

export type ConcernKind = 'incident' | 'alert' | 'budget'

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
  href: string
  since?: string
}

export interface ConcernInput {
  incidents: Incident[]
  alerts: Alert[]
  slos: SLO[]
  /** The environment the shell is filtered to, if any. */
  env?: string
  /** The shell's query string, kept on every link so a row does not throw away
   *  the window and environment the operator is looking at. */
  search?: string
}

/** A budget with a quarter or less of the allowance left is nearly spent. */
const BUDGET_LOW = 0.25
/** Burning at twice the sustainable rate exhausts a 30-day budget in 15 days. */
const BURN_FAST = 2
/** How many rows the band shows before it starts counting instead. */
const SHOWN = 5

const KIND_RANK: Record<ConcernKind, number> = { incident: 0, alert: 1, budget: 2 }

export function rankConcerns(input: ConcernInput): { concerns: Concern[]; more: number } {
  const { incidents, alerts, slos, env, search = '' } = input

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
      // The service page, not the alert list: it is where the RCA, the traces
      // and the deploys are, which is the next thing anybody needs.
      href: a.service ? `/services/${encodeURIComponent(a.service)}${search}` : `/alerts${search}`,
      since: a.firing_since ?? a.since,
    }))

  const fromBudgets: Concern[] = slos
    .filter((s) => {
      if (!s.enabled || !s.budget || !inScope(s.environment)) return false
      return s.budget.remaining_fraction <= BUDGET_LOW || s.budget.current_burn_rate >= BURN_FAST
    })
    .map((s) => ({
      key: `budget-${s.id}`,
      kind: 'budget' as const,
      // A budget that is gone is critical; one that is merely burning is not
      // yet, and saying so keeps the word critical worth something.
      severity: (s.budget!.remaining_fraction <= 0 ? 'critical' : 'warning') as 'critical' | 'warning',
      service: s.service,
      title: s.name,
      detail: s.budget!.summary,
      href: `/slos${search}`,
    }))

  const all = [...fromIncidents, ...fromAlerts, ...fromBudgets].sort((a, b) => {
    const byKind = KIND_RANK[a.kind] - KIND_RANK[b.kind]
    if (byKind !== 0) return byKind
    if (a.severity !== b.severity) return a.severity === 'critical' ? -1 : 1
    // Newest first: the thing that just started is the thing being asked about.
    return (b.since ?? '').localeCompare(a.since ?? '')
  })

  return { concerns: all.slice(0, SHOWN), more: Math.max(0, all.length - SHOWN) }
}
