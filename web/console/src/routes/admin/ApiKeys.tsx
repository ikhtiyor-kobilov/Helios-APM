import { useCallback, useEffect, useState } from 'react'
import type { FormEvent } from 'react'

import { useT } from '../../i18n/I18nProvider'
import { ApiError, createApiKey, getApiKeys, revokeApiKey } from '../../lib/api'
import type { ApiKey } from '../../lib/api'
import { formatRelative, perMinuteUnit } from '../../lib/format'
import { ChoiceCards } from '../../ui/ChoiceCards'
import { useConfirm } from '../../ui/Confirm'
import { CopyButton } from '../../ui/CopyButton'
import { SelectField } from '../../ui/Field'
import { Sheet } from '../../ui/Sheet'
import { useToast } from '../../ui/Toast'
import { ListEmpty } from './ListEmpty'
import { expiryFrom, keyHealth } from './keyHealth'
import './admin.css'

/*
 * API keys.
 *
 * The plaintext exists in one response and nowhere else, so it is displayed in
 * a box that stays until dismissed. Everything afterwards identifies a key by
 * its prefix, which is what makes a key in a log line revocable.
 *
 * Each row says what its dates mean — expired, expiring within a fortnight,
 * unused for a quarter — and a key can be rotated: a new one with the same
 * name, scope, service, quotas and lifetime, shown once, with the old one
 * left working until somebody has put the new one in place and revokes it.
 */

const SCOPES = ['ingest', 'read', 'write', 'admin'] as const
const LIFETIMES = ['0', '30', '90', '365'] as const
const DAY = 86_400_000

interface Shown {
  secret: string
  /** The key this one replaces, when it came from a rotation. */
  replaces?: ApiKey
}

export function ApiKeys() {
  const t = useT()
  const confirm = useConfirm()
  const toast = useToast()
  const [keys, setKeys] = useState<ApiKey[]>([])
  const [error, setError] = useState<string | null>(null)
  const [shown, setShown] = useState<Shown | null>(null)
  const [busy, setBusy] = useState(false)
  const [creating, setCreating] = useState(false)

  const [name, setName] = useState('')
  const [scope, setScope] = useState<string>('ingest')
  const [lifetime, setLifetime] = useState<string>('0')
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
      const expires = expiryFrom(Number(lifetime), Date.now())
      const created = await createApiKey({
        name,
        scopes: [scope],
        ...(expires ? { expires_at: expires } : {}),
        ...(Number(quotaRPS) > 0 ? { quota_rps: Number(quotaRPS) } : {}),
        ...(Number(quotaBytes) > 0 ? { quota_bytes_per_minute: Number(quotaBytes) } : {}),
      })
      setShown({ secret: created.key_shown_once })
      setName('')
      setQuotaRPS('')
      setQuotaBytes('')
      setLifetime('0')
      setCreating(false)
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
      if (shown?.replaces?.id === key.id) setShown({ secret: shown.secret })
      await load()
      toast.ok(t('keys.revoked', { key: key.name }))
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('keys.error.revoke'))
    }
  }

  async function rotate(key: ApiKey) {
    const yes = await confirm({
      title: t('keys.rotate.title', { key: key.name }),
      body: t('keys.rotate.body', { prefix: key.prefix }),
      confirmLabel: t('keys.rotate'),
    })
    if (!yes) return
    try {
      // The same lifetime from today, so a rotated 90-day key is another 90 days.
      const lifetimeMs = key.expires_at ? Date.parse(key.expires_at) - Date.parse(key.created_at) : 0
      const created = await createApiKey({
        name: key.name,
        scopes: key.scopes,
        ...(key.service ? { service: key.service } : {}),
        ...(lifetimeMs > 0 ? { expires_at: new Date(Date.now() + lifetimeMs).toISOString() } : {}),
        ...(key.quota_rps ? { quota_rps: key.quota_rps } : {}),
        ...(key.quota_bytes_per_minute ? { quota_bytes_per_minute: key.quota_bytes_per_minute } : {}),
      })
      setShown({ secret: created.key_shown_once, replaces: key })
      await load()
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('keys.error.create'))
    }
  }

  const now = Date.now()

  return (
    <div className="admin-panel">
      <div className="admin-toolbar admin-toolbar-split">
        <p className="admin-note">{t('keys.note')}</p>
        <button type="button" className="button button-primary" onClick={() => setCreating(true)}>
          <span aria-hidden="true">+ </span>
          {t('keys.create')}
        </button>
      </div>

      {error && (
        <p className="admin-error" role="alert">
          {error}
        </p>
      )}

      {shown && (
        <div className="admin-secret key-secret" role="status">
          <strong>{t('keys.copyNow')}</strong>
          <code>{shown.secret}</code>
          <CopyButton text={shown.secret} />
          {shown.replaces && (
            <p className="admin-note key-secret-replaces">
              {t('keys.rotate.then', { prefix: shown.replaces.prefix })}{' '}
              <button type="button" className="button button-danger" onClick={() => void revoke(shown.replaces!)}>
                {t('keys.rotate.revokeOld')}
              </button>
            </p>
          )}
          <button type="button" className="button" onClick={() => setShown(null)}>
            {t('keys.stored')}
          </button>
        </div>
      )}

      {creating && (
        <Sheet title={t('keys.create')} description={t('keys.note')} onClose={() => setCreating(false)}>
          <form data-guard className="sheet-form" onSubmit={onCreate}>
            <label className="users-field">
              <span>{t('keys.name')}</span>
              <input type="text" required placeholder={t('keys.name.placeholder')} value={name} onChange={(event) => setName(event.target.value)} />
            </label>
            <ChoiceCards
              legend={t('keys.scope')}
              value={scope}
              onChange={setScope}
              choices={SCOPES.map((value) => ({ value, label: value, hint: t(`keys.scope.${value}.hint`) }))}
            />
            <SelectField
              layout="stacked"
              label={t('keys.lifetime')}
              value={lifetime}
              onChange={setLifetime}
              options={LIFETIMES.map((value) => ({ value, label: t(`keys.lifetime.${value}`) }))}
            />
            <label className="users-field">
              <span>{t('keys.quotaRps')}</span>
              <input type="number" min={0} placeholder={t('keys.quotaRps.placeholder')} value={quotaRPS} onChange={(event) => setQuotaRPS(event.target.value)} />
            </label>
            <label className="users-field">
              <span>{t('keys.quotaBytes')}</span>
              <input type="number" min={0} placeholder={t('keys.quotaBytes.placeholder')} value={quotaBytes} onChange={(event) => setQuotaBytes(event.target.value)} />
            </label>
            <div className="sheet-actions">
              <button type="button" className="button" onClick={() => setCreating(false)}>
                {t('common.cancel')}
              </button>
              <button className="button button-primary" type="submit" disabled={busy}>
                {busy ? t('keys.creating') : t('keys.create')}
              </button>
            </div>
          </form>
        </Sheet>
      )}

      {keys.length === 0 ? (
        <ListEmpty
          loaded={loaded}
          failed={error !== null}
          action={
            <button type="button" className="button button-primary" onClick={() => setCreating(true)}>
              {t('keys.create')}
            </button>
          }
        >
          {t('keys.empty')}
        </ListEmpty>
      ) : (
        <div className="table-scroll">
          <table className="admin-table">
            <thead>
              <tr>
                <th scope="col">{t('admin.column.name')}</th>
                <th scope="col">{t('keys.column.scopes')}</th>
                <th scope="col">{t('admin.column.service')}</th>
                <th scope="col">{t('keys.column.quota')}</th>
                <th scope="col">{t('keys.column.lastUsed')}</th>
                <th scope="col">{t('keys.column.expires')}</th>
                <th scope="col">
                  <span className="visually-hidden">{t('admin.actions')}</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {keys.map((key) => {
                const health = keyHealth(key, now)
                return (
                  <tr key={key.id} className={shown?.replaces?.id === key.id ? 'key-replaced' : undefined}>
                    <td>
                      <div className="audit-who">
                        <span>{key.name}</span>
                        <code className="cell-sub">{key.prefix}…</code>
                      </div>
                    </td>
                    <td>{key.scopes.join(', ')}</td>
                    <td>{key.service || '—'}</td>
                    <td>{describeQuota(key)}</td>
                    <td title={key.last_used_at}>{key.last_used_at ? formatRelative(key.last_used_at) : t('keys.neverUsed')}</td>
                    <td>
                      {key.expires_at ? <span title={key.expires_at}>{formatRelative(key.expires_at)}</span> : t('keys.noExpiry')}
                      {health !== 'ok' && (
                        <>
                          {' '}
                          <span className={`key-health key-health-${health}`}>
                            {t(`keys.health.${health}`, { days: key.expires_at ? Math.max(0, Math.ceil((Date.parse(key.expires_at) - now) / DAY)) : 0 })}
                          </span>
                        </>
                      )}
                    </td>
                    <td className="admin-actions">
                      <button type="button" className="button" onClick={() => void rotate(key)}>
                        {t('keys.rotate')}
                      </button>
                      <button type="button" className="button" onClick={() => void revoke(key)}>
                        {t('keys.revoke')}
                      </button>
                    </td>
                  </tr>
                )
              })}
            </tbody>
          </table>
        </div>
      )}
    </div>
  )
}
