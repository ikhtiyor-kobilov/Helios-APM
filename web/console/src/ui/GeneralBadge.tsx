import { useT } from '../i18n/I18nProvider'
import { useOptionalQueryState } from '../state/query'
import { Pill } from './primitives'

/**
 * Marks a record that names no service — a rule that watches everything, a
 * change pushed to every service — while the console is narrowed to one
 * application. It is on the page because it applies to that application too,
 * and without the mark it would read as one of its own.
 *
 * Outside an application every record is general, so the mark says nothing
 * and is not drawn.
 */
export function GeneralBadge({ service }: { service: string | null | undefined }) {
  const t = useT()
  // Optional: a list drawn outside the shell (a test, an embedded panel) has
  // no selection, which is the same as none.
  const app = useOptionalQueryState()?.app ?? ''
  if (!app || service) return null
  return <Pill title={t('app.general.hint')}>{t('app.general')}</Pill>
}
