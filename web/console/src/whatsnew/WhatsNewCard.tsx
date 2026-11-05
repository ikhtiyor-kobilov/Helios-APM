import { Link, useLocation } from 'react-router'

import { useI18n } from '../i18n/I18nProvider'
import { withoutApp } from '../lib/app'
import { withoutPages } from '../ui/Pager'
import { useWhatsNew } from './WhatsNewProvider'
import './whatsNew.css'

/*
 * The one piece of news worth interrupting for, in a corner after sign-in.
 *
 * A card and not a dialog: the console is often opened because something is on
 * fire, and a modal is in the way at exactly that moment. It takes no focus and
 * covers no controls that matter, and it stays until answered, so the reload of
 * somebody who has not read it yet does not lose it.
 *
 * Any answer closes it for good, and everything else still unseen with it: the
 * count below the text says how much that was, and the page keeps all of it.
 */
export function WhatsNewCard() {
  const { t, tn } = useI18n()
  const { search } = useLocation()
  const { unseen, markAllSeen } = useWhatsNew()

  const entry = unseen.find((candidate) => candidate.highlight)
  if (!entry) return null

  const away = withoutPages(withoutApp(search))
  const more = unseen.length - 1

  return (
    <aside className="whats-new-card" role="status" aria-label={t('whatsnew.title')}>
      <div className="whats-new-card__head">
        <span className="whats-new-card__eyebrow">{t('whatsnew.title')}</span>
        <button type="button" className="toast-dismiss" onClick={markAllSeen}>
          <span className="visually-hidden">{t('whatsnew.dismiss')}</span>
          <svg viewBox="0 0 12 12" aria-hidden="true">
            <path d="M3 3l6 6M9 3l-6 6" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" />
          </svg>
        </button>
      </div>
      <h2 className="whats-new-card__title">{t(`whatsnew.entry.${entry.slug}.title`)}</h2>
      <p className="whats-new-card__body">{t(`whatsnew.entry.${entry.slug}.body`)}</p>
      <div className="whats-new-card__actions">
        <Link className="button button-primary" to={{ pathname: entry.link ?? '/whats-new', search: away }} onClick={markAllSeen}>
          {entry.link ? t('whatsnew.open') : t('whatsnew.seeAll')}
        </Link>
        {entry.link && (
          <Link className="button" to={{ pathname: '/whats-new', search: away }} onClick={markAllSeen}>
            {t('whatsnew.seeAll')}
          </Link>
        )}
        {more > 0 && <span className="whats-new-card__more">{tn('whatsnew.more', more)}</span>}
      </div>
    </aside>
  )
}
