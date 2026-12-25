import { Link, useLocation } from 'react-router'

import { useAuth } from '../auth/AuthProvider'
import { useT } from '../i18n/I18nProvider'

/*
 * The first owner's password comes from the deployment's settings, and the
 * shipped ones are public. The page to change it on is two clicks deep, so an
 * account still using it is told on every page until it does.
 */
export function FirstPasswordBanner() {
  const t = useT()
  const { principal } = useAuth()
  const { pathname } = useLocation()
  if (!principal?.first_password) return null

  return (
    <div className="connection-banner first-password" role="note">
      {t('firstPassword.note')}
      {pathname !== '/account' && <Link to="/account?tab=security">{t('firstPassword.change')}</Link>}
    </div>
  )
}
