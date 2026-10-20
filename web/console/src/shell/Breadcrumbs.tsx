import { Link, useLocation } from 'react-router'

import { useT } from '../i18n/I18nProvider'
import { crumbs } from './crumbs'

/** The trail above the page: application › section › the thing open. A
 *  page with nowhere to go back to draws none. */
export function Breadcrumbs() {
  const t = useT()
  const { pathname, search } = useLocation()
  const trail = crumbs(pathname, search)
  if (trail.length < 2) return null
  return (
    <nav className="crumbs" aria-label={t('shell.crumbs')}>
      <ol>
        {trail.map((crumb, i) => {
          const label = crumb.literal ? crumb.label : t(crumb.label)
          return (
            <li key={`${i}-${crumb.label}`}>
              {crumb.to ? (
                <Link to={crumb.to}>{label}</Link>
              ) : (
                <span aria-current="page" title={label}>
                  {label}
                </span>
              )}
            </li>
          )
        })}
      </ol>
    </nav>
  )
}
