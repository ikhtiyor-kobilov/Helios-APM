import { useCallback, useEffect, useState } from 'react'
import type { FormEvent } from 'react'

import { ApiError, createApiKey, getApiKeys, revokeApiKey } from '../../lib/api'
import type { ApiKey } from '../../lib/api'
import './admin.css'

/*
 * API keys.
 *
 * The plaintext exists in one response and nowhere else, so it is displayed in
 * a box that stays until dismissed. Everything afterwards identifies a key by
 * its prefix, which is what makes a key in a log line revocable.
 */

const SCOPES = ['ingest', 'read', 'write', 'admin'] as const

export function ApiKeys() {
  const [keys, setKeys] = useState<ApiKey[]>([])
  const [error, setError] = useState<string | null>(null)
  const [secret, setSecret] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)

  const [name, setName] = useState('')
  const [scope, setScope] = useState<string>('ingest')

  const load = useCallback(async () => {
    try {
      const response = await getApiKeys()
      setKeys(response.api_keys ?? [])
      setError(null)
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : 'The keys could not be read.')
    }
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  async function onCreate(event: FormEvent) {
    event.preventDefault()
    setBusy(true)
    try {
      const created = await createApiKey({ name, scopes: [scope] })
      setSecret(created.key_shown_once)
      setName('')
      await load()
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : 'The key could not be created.')
    } finally {
      setBusy(false)
    }
  }

  async function revoke(key: ApiKey) {
    if (!window.confirm(`Revoke ${key.name}? Anything using it stops working immediately.`)) return
    try {
      await revokeApiKey(key.id)
      await load()
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : 'The key could not be revoked.')
    }
  }

  return (
    <div className="admin-panel">
      <p className="admin-note">
        A key is narrowed by its scope as well as by the role of whoever created
        it. An ingest key writes telemetry and reads nothing.
      </p>

      {error && (
        <p className="admin-error" role="alert">
          {error}
        </p>
      )}

      {secret && (
        <div className="admin-secret">
          <strong>Copy this now — it is not shown again:</strong>
          <code>{secret}</code>
          <button
            type="button"
            className="button"
            onClick={() => void navigator.clipboard?.writeText(secret)}
          >
            Copy
          </button>
          <button type="button" className="button" onClick={() => setSecret(null)}>
            Dismiss
          </button>
        </div>
      )}

      <form className="admin-form" onSubmit={onCreate}>
        <input
          type="text"
          required
          placeholder="what is it for"
          aria-label="Key name"
          value={name}
          onChange={(event) => setName(event.target.value)}
        />
        <select aria-label="Scope" value={scope} onChange={(event) => setScope(event.target.value)}>
          {SCOPES.map((value) => (
            <option key={value} value={value}>
              {value}
            </option>
          ))}
        </select>
        <button className="button button-primary" type="submit" disabled={busy}>
          {busy ? 'Creating…' : 'Create key'}
        </button>
      </form>

      {keys.length === 0 ? (
        <p className="admin-empty">No keys yet.</p>
      ) : (
        <table className="admin-table">
          <thead>
            <tr>
              <th scope="col">Name</th>
              <th scope="col">Prefix</th>
              <th scope="col">Scopes</th>
              <th scope="col">Service</th>
              <th scope="col">Last used</th>
              <th scope="col">
                <span className="visually-hidden">Actions</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {keys.map((key) => (
              <tr key={key.id}>
                <td>{key.name}</td>
                <td>
                  <code>{key.prefix}</code>
                </td>
                <td>{key.scopes.join(', ')}</td>
                <td>{key.service || '—'}</td>
                <td>{key.last_used_at ? key.last_used_at.slice(0, 16).replace('T', ' ') : 'never'}</td>
                <td className="admin-actions">
                  <button type="button" className="button" onClick={() => void revoke(key)}>
                    Revoke
                  </button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </div>
  )
}
