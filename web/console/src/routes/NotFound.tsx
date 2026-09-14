import { Link, useLocation } from 'react-router'

import { PageHeader, Panel } from '../ui/primitives'
import { useI18n } from '../i18n/I18nProvider'

export function NotFound() {
  const { t, tx } = useI18n()
  const { pathname, search } = useLocation()

  return (
    <>
      <PageHeader title={t('notFound.title')} />
      <Panel>
        {/* The path is inside the sentence rather than either side of it: it
            does not sit in the same place in all three languages. */}
        <p>{tx('notFound.body', { path: <code>{pathname}</code> })}</p>
        <p>
          <Link to={{ pathname: '/', search }}>{t('notFound.back')}</Link>
        </p>
      </Panel>
    </>
  )
}
