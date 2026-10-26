import { useCallback, useEffect, useState } from 'react'
import type { FormEvent } from 'react'

import {
  ApiError,
  deleteSyntheticCheck,
  getSyntheticChecks,
  runSyntheticCheck,
  saveSyntheticCheck,
} from '../../lib/api'
import type { SyntheticCheck, SyntheticCheckInput, SyntheticSummary } from '../../lib/api'
import { formatPercent, formatRelative } from '../../lib/format'
import './admin.css'
import { useT } from '../../i18n/I18nProvider'
import { useToast } from '../../ui/Toast'
import { Select } from '../../ui/Select'

/*
 * Synthetic checks: URLs HELIOS asks on a schedule. Every other signal is a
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

export function Synthetics() {
  const t = useT()
  const toast = useToast()
  const [checks, setChecks] = useState<Row[]>([])
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const [editing, setEditing] = useState<number | null>(null)
  const [draft, setDraft] = useState<SyntheticCheckInput>(blank)

  const load = useCallback(async () => {
    try {
      setChecks((await getSyntheticChecks()).checks ?? [])
      setError(null)
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : t('synthetics.error.read'))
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

      <form className="admin-form admin-form-wide" onSubmit={(event) => void submit(event)}>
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
        <input
          type="number"
          min={10}
          aria-label={t('synthetics.interval')}
          value={draft.interval_seconds}
          onChange={number('interval_seconds')}
        />
        <input
          type="number"
          min={100}
          aria-label={t('synthetics.timeout')}
          value={draft.timeout_ms}
          onChange={number('timeout_ms')}
        />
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

      {checks.length === 0 ? (
        <p className="admin-empty">{t('synthetics.empty')}</p>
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
                    </td>
                    <td className="num">{day && day.runs > 0 ? formatPercent((day.runs - day.failures) / day.runs) : '—'}</td>
                    <td className="num">{day ? `${Math.round(day.avg_ms)} ms` : '—'}</td>
                    <td className="admin-actions">
                      <button type="button" className="button" onClick={() => void run(row)}>
                        {t('synthetics.runNow')}
                      </button>
                      <button type="button" className="button" onClick={() => edit(row)}>
                        {t('rules.edit')}
                      </button>
                      <button type="button" className="button" onClick={() => void remove(row)}>
                        {t('admin.delete')}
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
