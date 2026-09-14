import { Link } from 'react-router'

import { PageHeader } from '../ui/primitives'
import { useT } from '../i18n/I18nProvider'
import { guideEntries } from '../i18n/guide'
import './guide.css'

/*
 * How this console works, for somebody opening it for the first time.
 *
 * The first-run tour is four cards and is gone once it is dismissed; the
 * glossary defines the words. This is the read in between — what the product
 * is, what each pillar answers, and how the pieces join — and it stays on a
 * URL so it can be sent to the next person who joins the rota.
 *
 * Every section ends on the screen it describes, so the guide is a way into
 * the console rather than a page about it.
 */

export function Guide() {
  const t = useT()
  const entries = guideEntries(t)

  return (
    <>
      <PageHeader title={t('guide.title')} meta={t('guide.subtitle')} />
      <div className="guide">
        {entries.map((entry) => (
          <section className="guide__section" key={entry.id}>
            <h2 className="guide__title">{entry.title}</h2>
            <p className="guide__body">{entry.body}</p>
            {entry.to && (
              <p className="guide__link">
                <Link to={entry.to}>{entry.link}</Link>
              </p>
            )}
          </section>
        ))}

        <section className="guide__section">
          <h2 className="guide__title">{t('guide.next.title')}</h2>
          <p className="guide__body">{t('guide.next.body')}</p>
          <p className="guide__link">
            <Link to="/glossary">{t('glossary.title')}</Link>
          </p>
        </section>
      </div>
    </>
  )
}
