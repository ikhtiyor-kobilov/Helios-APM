import { useCallback, useEffect, useState } from 'react'

import { ApiError, getRegistry, updateRegistryEntry } from '../../lib/api'
import type { RegistryEntry } from '../../lib/api'
import './admin.css'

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
  const [entries, setEntries] = useState<RegistryEntry[]>([])
  const [error, setError] = useState<string | null>(null)

  const load = useCallback(async () => {
    try {
      const response = await getRegistry()
      setEntries(response.services ?? [])
      setError(null)
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : 'The registry could not be read.')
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
      setError(failure instanceof ApiError ? failure.message : 'The change could not be saved.')
      await load()
    }
  }

  return (
    <div className="admin-panel">
      <p className="admin-note">
        Tier 0 is "the instance stops without it" and tier 5 is "nobody is
        paged". The runbook is what an alert will link to.
      </p>

      {error && (
        <p className="admin-error" role="alert">
          {error}
        </p>
      )}

      {entries.length === 0 ? (
        <p className="admin-empty">
          No services yet. Connect one from Quick setup and it appears here.
        </p>
      ) : (
        <table className="admin-table">
          <thead>
            <tr>
              <th scope="col">Service</th>
              <th scope="col">Environment</th>
              <th scope="col">Owner</th>
              <th scope="col">Tier</th>
              <th scope="col">Repository</th>
              <th scope="col">Runbook</th>
              <th scope="col">Last seen</th>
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
                    aria-label={`Owner of ${entry.service}`}
                    defaultValue={entry.team}
                    onBlur={(event) => void save(entry, { team: event.target.value })}
                  />
                </td>
                <td>
                  <select
                    aria-label={`Tier of ${entry.service}`}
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
                    aria-label={`Repository of ${entry.service}`}
                    defaultValue={entry.repository_url}
                    onBlur={(event) => void save(entry, { repository_url: event.target.value })}
                  />
                </td>
                <td>
                  <input
                    type="url"
                    aria-label={`Runbook of ${entry.service}`}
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
