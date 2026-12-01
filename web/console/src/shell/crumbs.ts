import { UNASSIGNED_APP } from '../lib/app'

/*
 * Where the page is, as a trail of links: the application it is inside, the
 * section, and the one thing open in it.
 *
 * Derived from the URL alone — the path and ?app — so the trail is the same
 * whether the page was reached by clicks or by a pasted link, and it needs no
 * data the page has not loaded. Each link carries the console-wide part of
 * the query (the window, the environment, the application, the refresh) and
 * nothing a page set for itself: a transaction's ?name on the way back to the
 * list of transactions would be a filter nobody chose. The first link leaves
 * the application.
 */

// The parameters every page shares (state/query.tsx); the rest are a page's.
const SHARED = ['range', 'from', 'to', 'env', 'app', 'refresh', 'compare']

function shared(search: string, withApp: boolean): string {
  const from = new URLSearchParams(search)
  const out = new URLSearchParams()
  for (const key of SHARED) {
    const value = from.get(key)
    if (value !== null && (withApp || key !== 'app')) out.set(key, value)
  }
  const text = out.toString()
  return text ? `?${text}` : ''
}

export interface Crumb {
  /** A catalogue key, or a literal name when `literal` is set. */
  label: string
  literal?: boolean
  to?: string
}

// The sections that are one level below an application, by their path.
const SECTIONS: Record<string, string> = {
  '/map': 'nav.appMap',
  '/tiers': 'nav.tiers',
  '/transactions': 'nav.transactions',
  '/traces': 'nav.traces',
  '/databases': 'nav.databases',
  '/experience': 'nav.experience',
  '/backends': 'nav.remote',
  '/errors': 'nav.errors',
  '/problem': 'problem.crumb',
  '/performance': 'nav.performance',
  '/events': 'nav.events',
  '/alerts': 'nav.alerts',
  '/changes': 'nav.changes',
  '/logs': 'nav.logs',
  '/metrics': 'nav.metrics',
  '/services': 'nav.services',
  '/incidents': 'nav.incidents',
  '/infrastructure': 'nav.infrastructure',
  '/dashboards': 'nav.dashboards',
  '/report': 'nav.report',
  '/applications': 'nav.applications',
}

export function crumbs(pathname: string, search: string): Crumb[] {
  const params = new URLSearchParams(search)
  const app = params.get('app') ?? ''
  const keep = shared(search, true)
  const out: Crumb[] = []

  const appRoot = pathname.match(/^\/applications\/([^/]+)$/)
  const appName = appRoot ? decodeURIComponent(appRoot[1]!) : app
  if (appName) {
    out.push({ label: 'nav.applications', to: `/applications${shared(search, false)}` })
    out.push(
      appName === UNASSIGNED_APP
        ? { label: 'shell.app.unassigned', to: `/tiers${keep}` }
        : { label: appName, literal: true, to: `/applications/${encodeURIComponent(appName)}${keep}` },
    )
    if (appRoot) return last(out)
  }

  const [, first = '', second] = pathname.split('/')
  const section = `/${first}`
  if (section === '/transactions' && second === 'view') {
    out.push({ label: 'nav.transactions', to: `/transactions${keep}` })
    const name = params.get('name')
    if (name) out.push({ label: name, literal: true })
    return last(out)
  }
  if (section === '/traces' && second === 'compare') {
    // A fixed page under /traces, not a trace id: its own name, not "compare".
    out.push({ label: 'nav.traces', to: `/traces${keep}` })
    out.push({ label: 'compare.title' })
    return last(out)
  }
  const key = SECTIONS[section]
  if (!key) return out.length ? last(out) : []
  if (!(appName && section === '/applications')) out.push({ label: key, to: `${section}${keep}` })
  if (second) out.push({ label: decodeURIComponent(second), literal: true })
  return last(out)
}

// The last crumb is the page itself: not a link to where the reader already is.
function last(out: Crumb[]): Crumb[] {
  if (out.length) {
    const { to: _drop, ...here } = out[out.length - 1]!
    out[out.length - 1] = here
  }
  return out
}
