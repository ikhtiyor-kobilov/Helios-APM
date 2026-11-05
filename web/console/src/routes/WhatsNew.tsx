import { useEffect } from 'react'
import { Link, useLocation } from 'react-router'

import { useI18n } from '../i18n/I18nProvider'
import type { Params } from '../i18n/i18n'
import { withoutApp } from '../lib/app'
import { PageHeader, Pill } from '../ui/primitives'
import { withoutPages } from '../ui/Pager'
import { useWhatsNew } from '../whatsnew/WhatsNewProvider'
import type { WhatsNewEntry } from '../whatsnew/entries'
import '../whatsnew/whatsNew.css'

/** The entries of one day, keeping their order. */
function byDay(entries: readonly WhatsNewEntry[]): { date: string; entries: WhatsNewEntry[] }[] {
  const days: { date: string; entries: WhatsNewEntry[] }[] = []
  for (const entry of entries) {
    const day = days.at(-1)
    if (day?.date === entry.date) day.entries.push(entry)
    else days.push({ date: entry.date, entries: [entry] })
  }
  return days
}

/** A day in the reader's words. From the catalogue rather than Intl: Chrome has
 *  no month names for Uzbek, and writes this as "2026 M11 5". */
function spokenDate(date: string, t: (key: string, params?: Params) => string): string {
  const [year = '', month = '', day = ''] = date.split('-')
  const name = t('whatsnew.months').split(',')[Number(month) - 1] ?? month
  return t('whatsnew.date', { year, month: name, day: Number(day) })
}

/*
 * Everything that has changed, newest first. Opening it is what reading it
 * means, so it puts the bell out, and it marks what is new for the whole visit.
 */
export function WhatsNew() {
  const { t } = useI18n()
  const { search } = useLocation()
  const { entries, unseen, isNew, markAllSeen } = useWhatsNew()

  // Follows the count rather than running once: a page opened from a pasted
  // link is drawn before the server has said what has been seen.
  const unread = unseen.length
  useEffect(() => {
    if (unread > 0) markAllSeen()
  }, [unread, markAllSeen])

  const away = withoutPages(withoutApp(search))

  return (
    <>
      <PageHeader title={t('whatsnew.title')} meta={t('whatsnew.subtitle')} />
      {byDay(entries).map((day) => (
        <section className="whats-new-day" key={day.date}>
          <h2 className="whats-new-day__date">{spokenDate(day.date, t)}</h2>
          {day.entries.map((entry) => (
            <article className="whats-new-item" key={entry.id}>
              <div className="whats-new-item__head">
                <h3 className="whats-new-item__title">{t(`whatsnew.entry.${entry.slug}.title`)}</h3>
                <Pill>{t(`whatsnew.kind.${entry.kind}`)}</Pill>
                {isNew(entry) && <Pill>{t('whatsnew.new')}</Pill>}
              </div>
              <p className="whats-new-item__body">{t(`whatsnew.entry.${entry.slug}.body`)}</p>
              {entry.link && (
                <Link className="whats-new-item__link" to={{ pathname: entry.link, search: away }}>
                  {t('whatsnew.open')}
                </Link>
              )}
            </article>
          ))}
        </section>
      ))}
    </>
  )
}
