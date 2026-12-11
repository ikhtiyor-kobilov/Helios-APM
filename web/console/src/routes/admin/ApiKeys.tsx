import { useCallback, useEffect, useState } from 'react'
import type { FormEvent } from 'react'

import { ApiError, createApiKey, getApiKeys, revokeApiKey } from '../../lib/api'
import type { ApiKey } from '../../lib/api'
import { ListEmpty } from './ListEmpty'
import './admin.css'
import { useT } from '../../i18n/I18nProvider'
import { useConfirm } from '../../ui/Confirm'
import { useToast } from '../../ui/Toast'
import { Select } from '../../ui/Select'
import { CopyButton } from '../../ui/CopyButton'
import { perMinuteUnit } from '../../lib/format'

/*
 * API keys.
 *
 * The plaintext exists in one response and nowhere else, so it is displayed in
 * a box that stays until dismissed. Everything afterwards identifies a key by
 * its prefix, which is what makes a key in a log line revocable.
 */

const SCOPES = ['ingest', 'read', 'write', 'admin'] as const

export function ApiKeys() {
  const t = useT()
  const confirm = useConfirm()
  const toast = useToast()
  const [keys, setKeys] = useState<ApiKey[]>([])
  const [error, setError] = useState<string | null>(null)
  const [secret, setSecret] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)

  const [name, setName] = useState('')
  const [scope, setScope] = useState<string>('ingest')
  // Both quotas are blank by default, which the API reads as unlimited. A
  // number prefilled here would be a limit nobody chose.
  const [quotaRPS, setQuotaRPS] = useState('')
  const [quotaBytes, setQuotaBytes] = useState('')

  const [loaded, setLoaded] = useState(false)
  const load = useCallback(async () => {
    try {
      const response = await getApiKeys()
      setKeys(response.api_keys ?? [])
      setError(null)
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : t('keys.error.read'))
    } finally {
      setLoaded(true)
    }
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  async function onCreate(event: FormEvent) {
    event.preventDefault()
    setBusy(true)
    try {
      const created = await createApiKey({
        name,
        scopes: [scope],
        ...(Number(quotaRPS) > 0 ? { quota_rps: Number(quotaRPS) } : {}),
        ...(Number(quotaBytes) > 0 ? { quota_bytes_per_minute: Number(quotaBytes) } : {}),
      })
      setSecret(created.key_shown_once)
      setName('')
      setQuotaRPS('')
      setQuotaBytes('')
      await load()
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : t('keys.error.create'))
    } finally {
      setBusy(false)
    }
  }

  /** What a key is allowed to send, in one cell. An exporter that suddenly
   *  stops is read here first, so "unlimited" has to be visible rather than
   *  implied by an empty column. */
  function describeQuota(key: ApiKey): string {
    const parts: string[] = []
    if (key.quota_rps) parts.push(`${key.quota_rps}/s`)
    if (key.quota_bytes_per_minute) parts.push(`${Math.round(key.quota_bytes_per_minute / 1024)} KiB${perMinuteUnit()}`)
    return parts.length ? parts.join(', ') : t('keys.unlimited')
  }

  async function revoke(key: ApiKey) {
    const yes = await confirm({
      title: t('keys.revoke.title', { key: key.name }),
      body: t('keys.revoke.body'),
      confirmLabel: t('keys.revoke.confirm'),
      tone: 'danger',
    })
    if (!yes) return
    try {
      await revokeApiKey(key.id)
      await load()
      toast.ok(t('keys.revoked', { key: key.name }))
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('keys.error.revoke'))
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
          <strong>{t('keys.copyNow')}</strong>
          <code>{secret}</code>
          <CopyButton text={secret} />
          <button type="button" className="button" onClick={() => setSecret(null)}>
            {t('invitations.dismiss')}
          </button>
        </div>
      )}

      <form data-guard className="admin-form" onSubmit={onCreate}>
        <input
          type="text"
          required
          placeholder={t('keys.name.placeholder')}
          aria-label={t('keys.name')}
          value={name}
          onChange={(event) => setName(event.target.value)}
        />
        <Select
          label={t('keys.scope')}
          value={scope}
          onChange={setScope}
          options={SCOPES.map((value) => ({ value, label: value }))}
        />
        <input
          type="number"
          min={0}
          placeholder={t('keys.quotaRps.placeholder')}
          aria-label={t('keys.quotaRps')}
          value={quotaRPS}
          onChange={(event) => setQuotaRPS(event.target.value)}
        />
        <input
          type="number"
          min={0}
          placeholder={t('keys.quotaBytes.placeholder')}
          aria-label={t('keys.quotaBytes')}
          value={quotaBytes}
          onChange={(event) => setQuotaBytes(event.target.value)}
        />
        <button className="button button-primary" type="submit" disabled={busy}>
          {busy ? t('keys.creating') : t('keys.create')}
        </button>
      </form>

      {keys.length === 0 ? (
        <ListEmpty loaded={loaded} failed={error !== null}>
          {t('keys.empty')}
        </ListEmpty>
      ) : (
        <div className="table-scroll">
          <table className="admin-table">
            <thead>
              <tr>
                <th scope="col">{t('admin.column.name')}</th>
                <th scope="col">{t('keys.column.prefix')}</th>
                <th scope="col">{t('keys.column.scopes')}</th>
                <th scope="col">{t('admin.column.service')}</th>
                <th scope="col">{t('keys.column.quota')}</th>
                <th scope="col">{t('keys.column.lastUsed')}</th>
                <th scope="col">
                  <span className="visually-hidden">{t('admin.actions')}</span>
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
                  <td>{describeQuota(key)}</td>
                  <td>{key.last_used_at ? key.last_used_at.slice(0, 16).replace('T', ' ') : 'never'}</td>
                  <td className="admin-actions">
                    <button type="button" className="button" onClick={() => void revoke(key)}>
                      {t('keys.revoke')}
                    </button>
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
