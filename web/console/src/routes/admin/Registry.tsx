import { useCallback, useEffect, useState } from 'react'

import { ApiError, getRegistry, updateRegistryEntry } from '../../lib/api'
import type { RegistryEntry } from '../../lib/api'
import './admin.css'
import { useT } from '../../i18n/I18nProvider'

/*
 * The service registry: what telemetry discovered, paired with what a person
 * knows about it.
 *
 * Every field is saved on blur rather than behind a form button. The reason is
 * the moment this screen is used — somebody is filling in an owner and a
 * runbook for twenty services, and twenty round trips through a modal is how a
 * registry stays empty.
 */

const TIERS = [0, 1, 2, 3, 4, 5]

export function Registry() {
  const t = useT()
  const [entries, setEntries] = useState<RegistryEntry[]>([])
  const [error, setError] = useState<string | null>(null)

  const load = useCallback(async () => {
    try {
      const response = await getRegistry()
      setEntries(response.services ?? [])
      setError(null)
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : t('admin.error.registry'))
    }
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  async function save(entry: RegistryEntry, patch: Partial<RegistryEntry>) {
    setEntries((current) =>
      current.map((row) => (row.id === entry.id ? { ...row, ...patch } : row)),
    )
    try {
      await updateRegistryEntry(entry.service, { environment: entry.environment, ...patch })
      setError(null)
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : t('admin.error.save'))
      await load()
    }
  }

  return (
    <div className="admin-panel">
      <p className="admin-note">{t('registry.note')}</p>

      {error && (
        <p className="admin-error" role="alert">
          {error}
        </p>
      )}

      {entries.length === 0 ? (
        <p className="admin-empty">{t('registry.empty')}</p>
      ) : (
        <table className="admin-table">
          <thead>
            <tr>
              <th scope="col">{t('admin.column.service')}</th>
              <th scope="col">{t('admin.column.environment')}</th>
              <th scope="col">{t('admin.column.owner')}</th>
              <th scope="col">{t('admin.column.tier')}</th>
              <th scope="col">{t('admin.column.repository')}</th>
              <th scope="col">{t('admin.column.runbook')}</th>
              <th scope="col">{t('admin.column.lastSeen')}</th>
            </tr>
          </thead>
          <tbody>
            {entries.map((entry) => (
              <tr key={entry.id}>
                <td>{entry.display_name || entry.service}</td>
                <td>{entry.environment}</td>
                <td>
                  <input
                    type="text"
                    aria-label={t('registry.ownerOf', { service: entry.service })}
                    defaultValue={entry.team}
                    onBlur={(event) => void save(entry, { team: event.target.value })}
                  />
                </td>
                <td>
                  <select
                    aria-label={t('registry.tierOf', { service: entry.service })}
                    value={entry.tier}
                    onChange={(event) => void save(entry, { tier: Number(event.target.value) })}
                  >
                    {TIERS.map((tier) => (
                      <option key={tier} value={tier}>
                        {tier}
                      </option>
                    ))}
                  </select>
                </td>
                <td>
                  <input
                    type="url"
                    aria-label={t('registry.repositoryOf', { service: entry.service })}
                    defaultValue={entry.repository_url}
                    onBlur={(event) => void save(entry, { repository_url: event.target.value })}
                  />
                </td>
                <td>
                  <input
                    type="url"
                    aria-label={t('registry.runbookOf', { service: entry.service })}
                    defaultValue={entry.runbook_url}
                    onBlur={(event) => void save(entry, { runbook_url: event.target.value })}
                  />
                </td>
                <td>{entry.last_seen_at.slice(0, 16).replace('T', ' ')}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </div>
  )
}
