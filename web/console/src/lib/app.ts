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
