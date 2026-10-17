/*
 * The selected application, which lives in the URL as ?app= next to the window
 * and the environment.
 *
 * Choosing one is a change of place, not only of filter: an application opens
 * on its overview, the unassigned services on the services list (they have no
 * overview of their own), and choosing none goes back to the applications.
 */

/** The unassigned services, as the API names them in ?app=. Mirrors
 *  model.UnassignedApplication; no real application starts with a tilde. */
export const UNASSIGNED_APP = '~unassigned'

/** The search string with the application taken out and everything else kept. */
export function withoutApp(search: string): string {
  const params = new URLSearchParams(search)
  params.delete('app')
  const rest = params.toString()
  return rest ? `?${rest}` : ''
}

/** Where picking `app` in the top bar goes, carrying the rest of the query. */
export function appTarget(app: string, search: string): { pathname: string; search: string } {
  if (!app) return { pathname: '/applications', search: withoutApp(search) }

  const params = new URLSearchParams(search)
  params.set('app', app)
  const pathname = app === UNASSIGNED_APP ? '/services' : `/applications/${encodeURIComponent(app)}`
  return { pathname, search: `?${params.toString()}` }
}

/** A service on its own application's map. The application is the service's,
 *  not the selection's: a service page opened inside one application can be
 *  about a service of another. Unknown yet, the selection is dropped rather
 *  than trusted. */
export function serviceMapTarget(service: string, owner: string | null, search: string): { pathname: string; search: string } {
  const params = new URLSearchParams(search)
  if (owner) params.set('app', owner)
  else params.delete('app')
  params.set('service', service)
  return { pathname: '/map', search: `?${params.toString()}` }
}

/** Whether ?app= names something that is no longer there: an application
 *  retired, absent from the environment just picked, or from an old link.
 *  Every list under it would answer 404, so the selection is dropped. */
export function isStaleApp(
  app: string,
  known: { applications: readonly { name: string }[]; unassigned: readonly string[] },
): boolean {
  if (!app) return false
  if (app === UNASSIGNED_APP) return known.unassigned.length === 0
  return !known.applications.some((a) => a.name === app)
}
