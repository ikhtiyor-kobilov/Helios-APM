import { useEffect, useState } from 'react'
import { useSearchParams } from 'react-router'

import { useT } from '../../i18n/I18nProvider'
import { ApiError, getAudit } from '../../lib/api'
import type { AuditEntry } from '../../lib/api'
import { timeOf } from '../../lib/clock'
import { formatDay } from '../../lib/format'
import { NameSearch, useFilteredPage } from '../../ui/NameSearch'
import { Pager } from '../../ui/Pager'
import { SelectField } from '../../ui/Field'
import { describeAgent } from '../Account'
import { ListEmpty } from './ListEmpty'
import { KIND_FILTER, actionKind, actionPath, auditCSV, groupByDay } from './auditView'
import type { ActionKind } from './auditView'
import './admin.css'

/*
 * The audit trail, newest first.
 *
 * It is written by middleware rather than by handlers, so this list is every
 * mutating request the API served — including the ones it refused, which is
 * usually the more interesting half.
 *
 * "Who deleted that channel last week" is a filter, not a scroll: the kind of
 * change, refused only and the period go to the server (action, failed,
 * from), the name box narrows what came back. Rows are grouped under their
 * day, and what is on screen downloads as a CSV for a ticket.
 */

const KINDS: ActionKind[] = ['signin', 'create', 'change', 'delete', 'other']
const PERIODS = ['1', '7', '30', 'all'] as const

export function Audit() {
  const t = useT()
  const [params, setParams] = useSearchParams()
  const [entries, setEntries] = useState<AuditEntry[]>([])
  const [error, setError] = useState<string | null>(null)
  const [loaded, setLoaded] = useState(false)

  const kind = (params.get('kind') ?? '') as ActionKind | ''
  const failed = params.get('failed') === '1'
  const days = params.get('days') ?? '7'
  const set = (key: string, value: string) =>
    setParams(
      (previous) => {
        const next = new URLSearchParams(previous)
        if (value) next.set(key, value)
        else next.delete(key)
        next.delete('page')
        return next
      },
      { replace: true },
    )

  useEffect(() => {
    const controller = new AbortController()
    setLoaded(false)
    getAudit(
      {
        limit: 500,
        ...(kind && KIND_FILTER[kind] ? { action: KIND_FILTER[kind] } : {}),
        ...(failed ? { failed: true } : {}),
        ...(days !== 'all' ? { from: new Date(Date.now() - Number(days) * 86_400_000).toISOString() } : {}),
      },
      controller.signal,
    )
      .then((response) => {
        setEntries(response.entries ?? [])
        setError(null)
        setLoaded(true)
      })
      .catch((failure: unknown) => {
        if (controller.signal.aborted) return
        setError(failure instanceof ApiError ? failure.message : t('admin.error.audit'))
        setLoaded(true)
      })
    return () => controller.abort()
  }, [kind, failed, days])

  const ofKind = kind ? entries.filter((entry) => actionKind(entry.action) === kind) : entries
  const { filtered, shown, page } = useFilteredPage(
    ofKind,
    (entry) => [entry.actor, entry.action, entry.target_kind, entry.target_id, String(entry.status_code), entry.ip],
    50,
  )

  function download() {
    const blob = new Blob([auditCSV(filtered)], { type: 'text/csv;charset=utf-8' })
    const url = URL.createObjectURL(blob)
    const link = document.createElement('a')
    link.href = url
    link.download = `helios-audit-${new Date().toISOString().slice(0, 10)}.csv`
    link.click()
    URL.revokeObjectURL(url)
  }

  return (
    <div className="admin-panel">
      <p className="admin-note">{t('audit.note')}</p>

      <div className="audit-filters">
        <NameSearch label={t('audit.search')} />
        <div className="filter-chips" role="group" aria-label={t('audit.filter.kind')}>
          {(['', ...KINDS] as const).map((value) => (
            <button key={value || 'all'} type="button" className="button chip" aria-pressed={kind === value} onClick={() => set('kind', value)}>
              {t(`audit.kind.${value || 'all'}`)}
            </button>
          ))}
        </div>
        <button type="button" className="button chip" aria-pressed={failed} onClick={() => set('failed', failed ? '' : '1')}>
          {t('audit.failedOnly')}
        </button>
        <SelectField
          label={t('audit.period')}
          value={days}
          onChange={(value) => set('days', value === '7' ? '' : value)}
          options={PERIODS.map((value) => ({ value, label: t(`audit.period.${value}`) }))}
        />
        <button type="button" className="button audit-export" disabled={filtered.length === 0} onClick={download}>
          {t('audit.export', { count: filtered.length })}
        </button>
      </div>

      {error && (
        <p className="admin-error" role="alert">
          {error}
        </p>
      )}

      {ofKind.length === 0 ? (
        <ListEmpty loaded={loaded} failed={error !== null}>
          {kind || failed || days !== 'all' ? t('audit.empty.filtered') : t('audit.empty')}
        </ListEmpty>
      ) : filtered.length === 0 ? (
        <p className="admin-empty">{t('list.filter.none')}</p>
      ) : (
        <>
          <div className="table-scroll">
            <table className="admin-table audit-table">
              <thead>
                <tr>
                  <th scope="col">{t('admin.column.when')}</th>
                  <th scope="col">{t('admin.column.who')}</th>
                  <th scope="col">{t('admin.column.action')}</th>
                  <th scope="col">{t('admin.column.target')}</th>
                  <th scope="col">{t('admin.column.status')}</th>
                </tr>
              </thead>
              {groupByDay(shown).map((group) => (
                <tbody key={group.key}>
                  <tr className="audit-day">
                    <th scope="rowgroup" colSpan={5}>
                      {formatDay(group.first, true)}
                    </th>
                  </tr>
                  {group.entries.map((entry, index) => {
                    const what = actionKind(entry.action)
                    return (
                      <tr key={`${entry.occurred_at}-${index}`} className={entry.status_code >= 400 ? 'audit-refused' : undefined}>
                        <td className="num" title={entry.occurred_at}>
                          {timeOf(new Date(entry.occurred_at), true)}
                        </td>
                        <td>
                          <div className="audit-who">
                            <span>{entry.actor || t('audit.anonymous')}</span>
                            {(entry.ip || entry.user_agent) && (
                              <span className="cell-sub" title={entry.user_agent}>
                                {[entry.ip, entry.user_agent ? describeAgent(entry.user_agent) : ''].filter(Boolean).join(' · ')}
                              </span>
                            )}
                          </div>
                        </td>
                        <td>
                          <span className={`audit-kind audit-kind-${what}`}>{t(`audit.kind.${what}`)}</span> <code title={entry.action}>{actionPath(entry.action)}</code>
                        </td>
                        <td>{entry.target_id ? `${entry.target_kind} ${entry.target_id}` : entry.target_kind || '—'}</td>
                        <td>
                          <span className={`status-code status-${Math.floor(entry.status_code / 100)}xx`}>{entry.status_code}</span>
                        </td>
                      </tr>
                    )
                  })}
                </tbody>
              ))}
            </table>
          </div>
          <Pager page={page} />
        </>
      )}
    </div>
  )
}
