import { PageHeader } from '../ui/primitives'
import { useT } from '../i18n/I18nProvider'
import { glossaryEntries } from '../i18n/glossary'
import '../ui/explain.css'

/*
 * The glossary as a page, for the read somebody does before their first
 * incident rather than during one. The same strings back the inline explainers,
 * so the two can never drift apart.
 */

export function Glossary() {
  const t = useT()
  const entries = glossaryEntries(t)

  return (
    <>
      <PageHeader title={t('glossary.title')} meta={t('glossary.subtitle')} />
      <div className="glossary">
        {entries.map((entry) => (
          <section className="glossary__entry" key={entry.id}>
            <h2 className="glossary__term">{entry.term}</h2>
            <p className="glossary__short">{entry.short}</p>
            <p className="glossary__long">{entry.long}</p>
          </section>
        ))}
      </div>
    </>
  )
}
