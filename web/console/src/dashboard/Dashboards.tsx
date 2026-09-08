import { useState } from 'react'
import { Link, useNavigate } from 'react-router'

import { ApiError, createDashboard, deleteDashboard, getDashboards } from '../lib/api'
import type { Dashboard } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useI18n } from '../i18n/I18nProvider'
import { EmptyState, ErrorState, PageHeader, Panel, Spinner } from '../ui/primitives'
import './dashboard.css'

/*
 * The list of dashboards.
 *
 * Own first, then the ones a team shares — the API orders it that way, and the
 * console does not re-sort it: a list that opened with somebody else's
 * dashboard reads as though the wrong account is logged in.
 *
 * Creating one takes a name and nothing else. A wizard that asked for panels
 * up front would be asking before the person has seen an empty dashboard, and
 * the empty dashboard is what tells them what a panel is.
 */

export function Dashboards() {
  const { t, tn } = useI18n()
  const navigate = useNavigate()
  const [name, setName] = useState('')
  const [error, setError] = useState<string | null>(null)

  const dashboards = useResource<{ dashboards: Dashboard[] | null }>(
    (signal) => getDashboards(signal),
    [],
  )

  async function create() {
    const trimmed = name.trim()
    if (!trimmed) return
    try {
      const created = await createDashboard({ name: trimmed, panels: [] })
      setName('')
      navigate(`/dashboards/${created.id}/edit`)
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : t('dashboard.error.create'))
    }
  }

  async function remove(dashboard: Dashboard) {
    try {
      await deleteDashboard(dashboard.id)
      dashboards.reload()
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : t('dashboard.error.delete'))
    }
  }

  const rows = dashboards.data?.dashboards ?? []

  return (
    <div className="dashboard-page">
      <PageHeader
        title={t('nav.dashboards')}
        actions={
          <div className="dashboard-create">
            <label>
              <span className="dashboard-create__label">{t('dashboard.name')}</span>
              <input
                value={name}
                onChange={(event) => setName(event.target.value)}
                onKeyDown={(event) => {
                  if (event.key === 'Enter') void create()
                }}
              />
            </label>
            <button type="button" className="button button-primary" onClick={() => void create()}>
              {t('dashboard.create')}
            </button>
          </div>
        }
      />

      {error && (
        <p className="dashboard-error" role="alert">
          {error}
        </p>
      )}

      {dashboards.loading && <Spinner label={t('common.loading')} />}
      {dashboards.error && <ErrorState error={dashboards.error} onRetry={dashboards.reload} />}

      {!dashboards.loading && rows.length === 0 && <EmptyState title={t('dashboard.empty.list')} />}

      {rows.length > 0 && (
        <Panel title={t('dashboard.yours')}>
          <ul className="dashboard-list">
            {rows.map((dashboard) => (
              <li key={dashboard.id} className="dashboard-list__row">
                <Link className="dashboard-list__name" to={`/dashboards/${dashboard.id}`}>
                  {dashboard.name}
                </Link>
                <span className="dashboard-list__meta">
                  {tn('dashboard.panelCount', (dashboard.panels ?? []).length)}
                  {dashboard.team_id ? ` · ${t('dashboard.shared')}` : ''}
                </span>
                <button
                  type="button"
                  className="dashboard-list__delete"
                  onClick={() => void remove(dashboard)}
                >
                  {t('dashboard.delete')}
                </button>
              </li>
            ))}
          </ul>
        </Panel>
      )}
    </div>
  )
}
