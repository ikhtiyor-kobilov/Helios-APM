import type { ReactNode } from 'react'
import { Navigate, useLocation } from 'react-router'

import { useT } from '../i18n/I18nProvider'
import { EmptyState, Panel } from '../ui/primitives'
import { useAuth } from './AuthProvider'
import { sectionOfPage } from './sections'

/*
 * Guards decide what is reachable, never what is enforced. The API refuses on
 * its own; hiding a control the caller cannot use is a courtesy, not a
 * security boundary, and treating it as one is how a console ships a hole.
 */

/** Sends an anonymous visitor to the login screen, keeping where they were
 *  going so a deep link survives the round trip. */
export function RequireAuth({ children }: { children: ReactNode }) {
  const { principal, ready, unreachable } = useAuth()
  const location = useLocation()

  // Rendering the login screen before /auth/me has settled would flash it at
  // somebody who is already signed in.
  if (!ready) return <div className="auth-pending" role="status" aria-live="polite" />

  // The API could not say who this is. A login form that will fail the same
  // way is not the useful answer; the page's own error is.
  if (!principal && unreachable) return <>{children}</>

  if (!principal) {
    const next = `${location.pathname}${location.search}`
    return <Navigate to={`/login?next=${encodeURIComponent(next)}`} replace />
  }
  return <>{children}</>
}

/** Says so, in place of a page this account is not shown. Without it the page
 *  would draw and every panel on it would report a refusal of its own. */
export function SectionGate({ children }: { children: ReactNode }) {
  const t = useT()
  const { canSee } = useAuth()
  const { pathname } = useLocation()
  if (canSee(sectionOfPage(pathname))) return <>{children}</>
  return (
    <Panel>
      <EmptyState title={t('sectionGate.title')} hint={t('sectionGate.hint')} />
    </Panel>
  )
}

/** Renders its children only for a principal that holds the permission. */
export function RequirePermission({
  permission,
  children,
  fallback = null,
}: {
  permission: string
  children: ReactNode
  fallback?: ReactNode
}) {
  const { can } = useAuth()
  return can(permission) ? <>{children}</> : <>{fallback}</>
}
