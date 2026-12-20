import { useState } from 'react'
import type { FormEvent } from 'react'
import { Link, useNavigate } from 'react-router'

import { useAuth } from '../auth/AuthProvider'
import { useResource } from '../hooks/useResource'
import { useI18n } from '../i18n/I18nProvider'
import { ApiError, createDashboard, getDashboards } from '../lib/api'
import type { Dashboard } from '../lib/api'
import { formatRelative } from '../lib/format'
import { EmptyState, ErrorState, PageHeader, Panel, Pill, Spinner } from '../ui/primitives'

import './dashboards.css'

/*
 * The dashboards a person built, and the ones others shared. A new one is a
 * name; its charts are added on its own page, where they can be seen.
 */
export function Dashboards() {
  const { t, tn } = useI18n()
  const navigate = useNavigate()
  const { principal } = useAuth()
  const list = useResource((signal) => getDashboards(signal), [])
  const [name, setName] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const me = principal?.user?.id
  const all = list.data?.dashboards ?? []
  const mine = all.filter((d) => d.owner_id === me)
  const shared = all.filter((d) => d.owner_id !== me)

  async function create(event: FormEvent) {
    event.preventDefault()
    setBusy(true)
    try {
      const made = await createDashboard({ name: name.trim(), panels: [], shared: false })
      navigate(`/dashboards/${made.id}?edit=1`)
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : t('dashboards.failed'))
      setBusy(false)
    }
  }

  const row = (d: Dashboard) => (
    <li key={d.id} className="dashboard-row">
      <Link to={`/dashboards/${d.id}`} className="dashboard-row-name">
        {d.name}
      </Link>
      <span className="cell-sub">{tn('dashboards.panels', d.panels.length)}</span>
      {d.owner_id !== me && <span className="cell-sub">{d.owner}</span>}
      {d.shared && d.owner_id === me && <Pill>{t('dashboards.shared')}</Pill>}
      <span className="cell-sub" title={d.updated_at}>
        {formatRelative(d.updated_at)}
      </span>
    </li>
  )

  return (
    <div className="page dashboards">
      <PageHeader title={t('nav.dashboards')} meta={t('dashboards.meta')} />

      <Panel title={t('dashboards.new')}>
        <form className="dashboard-create" onSubmit={(event) => void create(event)}>
          <label className="field field-stacked">
            <span className="field-label">{t('dashboards.name')}</span>
            <input required maxLength={80} value={name} onChange={(event) => setName(event.target.value)} />
          </label>
          <button type="submit" className="button button-primary" disabled={busy || !name.trim()}>
            {t('dashboards.create')}
          </button>
        </form>
        {error && (
          <p className="admin-error" role="alert">
            {error}
          </p>
        )}
      </Panel>

      {list.error ? (
        <ErrorState error={list.error} onRetry={list.reload} />
      ) : !list.data ? (
        <Spinner />
      ) : (
        <>
          <Panel title={t('dashboards.mine')}>
            {mine.length === 0 ? <EmptyState title={t('dashboards.mine.none')} hint={t('dashboards.mine.hint')} /> : <ul className="dashboard-list">{mine.map(row)}</ul>}
          </Panel>
          {shared.length > 0 && (
            <Panel title={t('dashboards.others')}>
              <ul className="dashboard-list">{shared.map(row)}</ul>
            </Panel>
          )}
        </>
      )}
    </div>
  )
}
