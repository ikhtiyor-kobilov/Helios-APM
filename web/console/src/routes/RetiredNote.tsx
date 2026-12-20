import { useAuth } from '../auth/AuthProvider'
import { useT } from '../i18n/I18nProvider'
import { ApiError, restoreService, retireService } from '../lib/api'
import type { RetiredService } from '../lib/api'
import { useToast } from '../ui/Toast'
import '../transactions/transactions.css'

/*
 * Retiring hides a service from the console's lists; it does not stop the
 * service sending. When one keeps sending, its requests and the transactions
 * it starts are left out of the page while the map and the traces still show
 * it — an application read as idle and nothing said why. This names it, and
 * offers the restore to whoever may undo the retiring.
 */

export function retiredNames(retired: readonly RetiredService[]): string {
  return [...new Set(retired.map((r) => r.service))].join(', ')
}

interface Props {
  retired: readonly RetiredService[]
  onRestored: () => void
}

// Split so a page with nothing retired asks no context for anything.
export function RetiredNote(props: Props) {
  return props.retired.length === 0 ? null : <RetiredNoteBody {...props} />
}

function RetiredNoteBody({ retired, onRestored }: Props) {
  const t = useT()
  const { can } = useAuth()
  const toast = useToast()

  async function restore(row: RetiredService) {
    try {
      await restoreService(row.service, row.environment)
      toast.ok(t('registry.restored', { service: row.service }), {
        label: t('common.undo'),
        run: () => void retireService(row.service, row.environment).then(onRestored, () => toast.error(t('admin.error.save'))),
      })
      onRestored()
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('admin.error.save'))
    }
  }

  return (
    <div className="tx-unrouted" role="note">
      <strong>{t('retired.note', { services: retiredNames(retired) })}</strong>
      <p>{t('retired.note.why')}</p>
      {can('services:write') && (
        <p className="retired-actions">
          {retired.map((row) => (
            <button key={`${row.service}\u0000${row.environment}`} type="button" className="button" onClick={() => void restore(row)}>
              {t('retired.restore', { service: row.environment ? `${row.service} · ${row.environment}` : row.service })}
            </button>
          ))}
        </p>
      )}
    </div>
  )
}
