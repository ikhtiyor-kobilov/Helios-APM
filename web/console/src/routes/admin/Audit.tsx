import { useEffect, useState } from 'react'

import { ApiError, getAudit } from '../../lib/api'
import type { AuditEntry } from '../../lib/api'
import './admin.css'

/*
 * The audit trail, newest first.
 *
 * It is written by middleware rather than by handlers, so this list is every
 * mutating request the API served — including the ones it refused, which is
 * usually the more interesting half.
 */

export function Audit() {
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
        setError(failure instanceof ApiError ? failure.message : 'The audit log could not be read.')
      })
    return () => controller.abort()
  }, [])

  return (
    <div className="admin-panel">
      <p className="admin-note">
        Every mutating request, with the status it ended in. A 403 here is
        somebody discovering the edge of what they may do.
      </p>

      {error && (
        <p className="admin-error" role="alert">
          {error}
        </p>
      )}

      {entries.length === 0 ? (
        <p className="admin-empty">Nothing has been changed yet.</p>
      ) : (
        <table className="admin-table">
          <thead>
            <tr>
              <th scope="col">When</th>
              <th scope="col">Who</th>
              <th scope="col">Action</th>
              <th scope="col">Target</th>
              <th scope="col">Status</th>
            </tr>
          </thead>
          <tbody>
            {entries.map((entry, index) => (
              <tr key={`${entry.occurred_at}-${index}`}>
                <td>{entry.occurred_at.slice(0, 19).replace('T', ' ')}</td>
                <td>{entry.actor || 'anonymous'}</td>
                <td>
                  <code>{entry.action}</code>
                </td>
                <td>{entry.target_id ? `${entry.target_kind} ${entry.target_id}` : entry.target_kind || '—'}</td>
                <td>{entry.status_code}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </div>
  )
}
