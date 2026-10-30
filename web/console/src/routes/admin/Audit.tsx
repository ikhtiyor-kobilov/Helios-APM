import { useEffect, useState } from 'react'

import { ApiError, getAudit } from '../../lib/api'
import type { AuditEntry } from '../../lib/api'
import './admin.css'
import { useT } from '../../i18n/I18nProvider'

/*
 * The audit trail, newest first.
 *
 * It is written by middleware rather than by handlers, so this list is every
 * mutating request the API served — including the ones it refused, which is
 * usually the more interesting half.
 */

export function Audit() {
  const t = useT()
  const [entries, setEntries] = useState<AuditEntry[]>([])
  const [error, setError] = useState<string | null>(null)

  useEffect(() => {
    const controller = new AbortController()
    getAudit({ limit: 200 }, controller.signal)
      .then((response) => {
        setEntries(response.entries ?? [])
        setError(null)
      })
      .catch((failure: unknown) => {
        if (controller.signal.aborted) return
        setError(failure instanceof ApiError ? failure.message : t('admin.error.audit'))
      })
    return () => controller.abort()
  }, [])

  return (
    <div className="admin-panel">
      <p className="admin-note">{t('audit.note')}</p>

      {error && (
        <p className="admin-error" role="alert">
          {error}
        </p>
      )}

      {entries.length === 0 ? (
        <p className="admin-empty">{t('audit.empty')}</p>
      ) : (
        <div className="table-scroll">
          <table className="admin-table">
            <thead>
              <tr>
                <th scope="col">{t('admin.column.when')}</th>
                <th scope="col">{t('admin.column.who')}</th>
                <th scope="col">{t('admin.column.action')}</th>
                <th scope="col">{t('admin.column.target')}</th>
                <th scope="col">{t('admin.column.status')}</th>
              </tr>
            </thead>
            <tbody>
              {entries.map((entry, index) => (
                <tr key={`${entry.occurred_at}-${index}`}>
                  <td>{entry.occurred_at.slice(0, 19).replace('T', ' ')}</td>
                  <td>{entry.actor || t('audit.anonymous')}</td>
                  <td>
                    <code>{entry.action}</code>
                  </td>
                  <td>{entry.target_id ? `${entry.target_kind} ${entry.target_id}` : entry.target_kind || '—'}</td>
                  <td>
                    <span className={`status-code status-${Math.floor(entry.status_code / 100)}xx`}>{entry.status_code}</span>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  )
}
