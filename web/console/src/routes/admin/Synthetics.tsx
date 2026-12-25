import { useCallback, useEffect, useState } from 'react'
import type { FormEvent } from 'react'

import { RequirePermission } from '../../auth/guards'
import {
  ApiError,
  deleteSyntheticCheck,
  getSyntheticChecks,
  runSyntheticCheck,
  saveSyntheticCheck,
} from '../../lib/api'
import type { SyntheticCheck, SyntheticCheckInput, SyntheticSummary } from '../../lib/api'
import { formatPercent, formatRelative } from '../../lib/format'
import { useConfirm } from '../../ui/Confirm'
import { ListEmpty } from './ListEmpty'
import './admin.css'
import { useT } from '../../i18n/I18nProvider'
import { useToast } from '../../ui/Toast'
import { Select } from '../../ui/Select'

/*
 * Synthetic checks: URLs SIRIUS asks on a schedule. Every other signal is a
 * by-product of real traffic, so a service nobody called at 03:00 looks the
 * same as one that was down; a check is the answer that does not wait for a
 * user. Alerting on one is a `synthetic` rule on the Rules tab.
 */

type Row = SyntheticCheck & { last_24h: SyntheticSummary | null }

function blank(): SyntheticCheckInput {
  return {
    name: '',
    url: '',
    method: 'GET',
    expect_status: 0,
    contains: '',
    interval_seconds: 60,
    timeout_ms: 5000,
    enabled: true,
    service: '',
    environment: '',
  }
}

/** Under two weeks is when it is somebody's job: automatic renewal runs at
 *  thirty days, so a certificate this close was not renewed. */
const CERT_SOON_DAYS = 14

function CertificateLeft({ until }: { until: string }) {
  const t = useT()
  const days = Math.floor((new Date(until).getTime() - Date.now()) / 86_400_000)
  return (
    <div className={days < CERT_SOON_DAYS ? 'admin-status-failed' : 'admin-faint'}>
      {days < 0 ? t('synthetics.cert.expired') : t('synthetics.cert.left', { days })}
    </div>
  )
}

export function Synthetics() {
  const t = useT()
  const toast = useToast()
  const [checks, setChecks] = useState<Row[]>([])
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const [editing, setEditing] = useState<number | null>(null)
  const [draft, setDraft] = useState<SyntheticCheckInput>(blank)

  const [loaded, setLoaded] = useState(false)
  const confirm = useConfirm()
  const load = useCallback(async () => {
    try {
      setChecks((await getSyntheticChecks()).checks ?? [])
      setError(null)
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : t('synthetics.error.read'))
    } finally {
      setLoaded(true)
    }
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  function reset() {
    setEditing(null)
    setDraft(blank())
  }

  function edit(row: Row) {
    const { id, last_24h: _summary, ...rest } = row
    setEditing(id)
    setDraft(rest)
  }

  async function submit(event: FormEvent) {
    event.preventDefault()
    setBusy(true)
    try {
      await saveSyntheticCheck(editing, draft)
      toast.ok(t('synthetics.saved', { check: draft.name }))
      reset()
      await load()
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('synthetics.error.save'))
    } finally {
      setBusy(false)
    }
  }

  async function run(row: Row) {
    try {
      const result = await runSyntheticCheck(row.id)
      if (result.ok) toast.ok(t('synthetics.run.ok', { check: row.name, ms: Math.round(result.duration_ms) }))
      else toast.error(t('synthetics.run.failed', { check: row.name, error: result.error ?? '' }))
      await load()
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('synthetics.error.save'))
    }
  }

  async function remove(row: Row) {
    const yes = await confirm({
      title: t('confirm.delete.title', { name: row.name }),
      body: t('synthetics.delete.body'),
      confirmLabel: t('admin.delete'),
      tone: 'danger',
    })
    if (!yes) return
    try {
      await deleteSyntheticCheck(row.id)
      if (editing === row.id) reset()
      await load()
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('synthetics.error.save'))
    }
  }

  const number = (key: keyof SyntheticCheckInput) => (event: React.ChangeEvent<HTMLInputElement>) =>
    setDraft({ ...draft, [key]: Number(event.target.value) })

  return (
    <div className="admin-panel">
      <p className="admin-note">{t('synthetics.note')}</p>
      {error && (
        <p className="admin-error" role="alert">
          {error}
        </p>
      )}

      <RequirePermission permission="alerts:write" fallback={<p className="admin-note">{t('admin.readOnly')}</p>}>
        <form data-guard className="admin-form admin-form-wide" onSubmit={(event) => void submit(event)}>
          <input
            required
            aria-label={t('synthetics.name')}
            placeholder={t('synthetics.name')}
            value={draft.name}
            onChange={(event) => setDraft({ ...draft, name: event.target.value })}
          />
          <input
            required
            type="url"
            aria-label={t('synthetics.url')}
            placeholder="https://shop.example.com/health"
            value={draft.url}
            onChange={(event) => setDraft({ ...draft, url: event.target.value })}
          />
          <Select
            label={t('synthetics.method')}
            value={draft.method}
            onChange={(value) => setDraft({ ...draft, method: value as 'GET' | 'HEAD' })}
            options={[
              { value: 'GET', label: 'GET' },
              { value: 'HEAD', label: 'HEAD' },
            ]}
          />
          <input
            type="number"
            aria-label={t('synthetics.expectStatus')}
            placeholder={t('synthetics.expectStatus.placeholder')}
            value={draft.expect_status || ''}
            onChange={number('expect_status')}
          />
          <input
            aria-label={t('synthetics.contains')}
            placeholder={t('synthetics.contains.placeholder')}
            value={draft.contains}
            onChange={(event) => setDraft({ ...draft, contains: event.target.value })}
          />
          {/* Labels that stay on screen: these two always hold a value, so a
              placeholder would never show and the form read "60" and "5000". */}
          <label className="admin-labelled">
            <span>{t('synthetics.interval')}</span>
            <input type="number" min={30} value={draft.interval_seconds} onChange={number('interval_seconds')} />
          </label>
          <label className="admin-labelled">
            <span>{t('synthetics.timeout')}</span>
            <input type="number" min={100} value={draft.timeout_ms} onChange={number('timeout_ms')} />
          </label>
          <input
            aria-label={t('common.service')}
            placeholder={t('synthetics.service.placeholder')}
            value={draft.service}
            onChange={(event) => setDraft({ ...draft, service: event.target.value })}
          />
          <button className="button button-primary" type="submit" disabled={busy}>
            {editing === null ? t('synthetics.add') : t('synthetics.save')}
          </button>
          {editing !== null && (
            <button type="button" className="button" onClick={reset}>
              {t('incidents.cancel')}
            </button>
          )}
        </form>
      </RequirePermission>

      {checks.length === 0 ? (
        <ListEmpty loaded={loaded} failed={error !== null}>
          {t('synthetics.empty')}
        </ListEmpty>
      ) : (
        <div className="table-scroll">
          <table className="admin-table">
            <thead>
              <tr>
                <th scope="col">{t('admin.column.name')}</th>
                <th scope="col">{t('synthetics.url')}</th>
                <th scope="col">{t('synthetics.column.last')}</th>
                <th scope="col" className="num">
                  {t('synthetics.column.availability')}
                </th>
                <th scope="col" className="num">
                  {t('synthetics.column.avg')}
                </th>
                <th scope="col">
                  <span className="visually-hidden">{t('admin.actions')}</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {checks.map((row) => {
                const day = row.last_24h
                return (
                  <tr key={row.id} className={row.enabled ? undefined : 'admin-row-off'}>
                    <td>{row.name}</td>
                    <td className="admin-faint">
                      {row.method} {row.url}
                    </td>
                    <td className={day ? (day.last_ok ? 'admin-status-sent' : 'admin-status-failed') : undefined}>
                      {day
                        ? `${day.last_ok ? t('synthetics.passed') : day.last_error || t('synthetics.failed')} · ${formatRelative(day.last_at)}`
                        : t('synthetics.neverRun')}
                      {day?.cert_expires_at && <CertificateLeft until={day.cert_expires_at} />}
                    </td>
                    <td className="num">{day && day.runs > 0 ? formatPercent((day.runs - day.failures) / day.runs) : '—'}</td>
                    <td className="num">{day ? `${Math.round(day.avg_ms)} ms` : '—'}</td>
                    <td className="admin-actions">
                      <RequirePermission permission="alerts:write">
                        <button type="button" className="button" onClick={() => void run(row)}>
                          {t('synthetics.runNow')}
                        </button>
                        <button type="button" className="button" onClick={() => edit(row)}>
                          {t('rules.edit')}
                        </button>
                        <button type="button" className="button" onClick={() => void remove(row)}>
                          {t('admin.delete')}
                        </button>
                      </RequirePermission>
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
