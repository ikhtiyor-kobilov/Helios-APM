import { Link, useLocation } from 'react-router'

import { useCanSee } from '../auth/AuthProvider'
import { sectionOfPage } from '../auth/sections'
import { useT } from '../i18n/I18nProvider'

/*
 * The parts of an application or an API, one button each, each opened as a window
 * over the page it was asked from. A plain link: the navigator around every page
 * turns it into the window (WindowStack), so what it says here is only where to go.
 */

export interface QuickLink {
  labelKey: string
  pathname: string
  /** The page's own filters, on top of the console's time range and application. */
  params?: Record<string, string>
}

const CONSOLE_WIDE = ['app', 'env', 'range', 'from', 'to', 'refresh']

export function quickSearch(search: string, params: Record<string, string> = {}): string {
  const current = new URLSearchParams(search)
  const next = new URLSearchParams()
  for (const key of CONSOLE_WIDE) {
    const value = current.get(key)
    if (value !== null) next.set(key, value)
  }
  for (const [key, value] of Object.entries(params)) next.set(key, value)
  const out = next.toString()
  return out ? `?${out}` : ''
}

export function QuickOpen({ links }: { links: readonly QuickLink[] }) {
  const t = useT()
  const { search } = useLocation()
  const canSee = useCanSee()
  return (
    <nav className="quick-open" aria-label={t('quick.label')}>
      {links.filter((link) => canSee(sectionOfPage(link.pathname))).map((link) => (
        <Link key={link.labelKey} className="quick-open-item" to={{ pathname: link.pathname, search: quickSearch(search, link.params) }}>
          {t(link.labelKey)}
        </Link>
      ))}
    </nav>
  )
}

/** What one service answers for. */
export function serviceLinks(service: string): QuickLink[] {
  return [
    { labelKey: 'quick.errors', pathname: '/errors', params: { service } },
    { labelKey: 'quick.slow', pathname: '/transactions', params: { entry: service, problem: 'slow' } },
    { labelKey: 'quick.connections', pathname: '/databases' },
    { labelKey: 'quick.tiers', pathname: '/tiers', params: { tier: service } },
    { labelKey: 'quick.transactions', pathname: '/transactions', params: { entry: service } },
    { labelKey: 'quick.logs', pathname: '/logs', params: { service } },
  ]
}

/** What one API call touches. */
export function transactionLinks(service: string, name: string): QuickLink[] {
  return [
    { labelKey: 'quick.errors', pathname: '/errors', params: { service, q: name } },
    { labelKey: 'quick.traces', pathname: '/traces', params: { service, operation: name } },
    { labelKey: 'quick.failedTraces', pathname: '/traces', params: { service, operation: name, status: 'error' } },
    { labelKey: 'quick.connections', pathname: '/databases' },
    { labelKey: 'quick.tiers', pathname: '/tiers', params: { tier: service } },
    { labelKey: 'quick.logs', pathname: '/logs', params: { service } },
  ]
}
