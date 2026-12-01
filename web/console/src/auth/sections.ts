/*
 * Which section of the console each page is. An account can be denied a section
 * (internal/auth/section.go): the API refuses its data on its own, and this is how
 * the console knows not to offer the page. A page not listed here is part of none.
 */
const SECTION_OF_PAGE: Record<string, string> = {
  '/map': 'map',
  '/transactions': 'transactions',
  '/traces': 'traces',
  '/errors': 'errors',
  '/problem': 'errors',
  '/performance': 'performance',
  '/databases': 'databases',
  '/experience': 'experience',
  '/backends': 'databases',
  '/logs': 'logs',
  '/metrics': 'metrics',
  '/infrastructure': 'infrastructure',
  '/resources': 'infrastructure',
  '/changes': 'changes',
  '/alerts': 'alerts',
  '/events': 'incidents',
  '/incidents': 'incidents',
  '/dashboards': 'dashboards',
}

export function sectionOfPage(pathname: string): string | undefined {
  const top = `/${pathname.split('/')[1] ?? ''}`
  return SECTION_OF_PAGE[top]
}
