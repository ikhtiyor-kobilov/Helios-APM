import { useState } from 'react'
import { useNavigate } from 'react-router'

import { ApiError, createDashboard, deleteDashboard, getDashboards } from '../lib/api'
import type { Dashboard } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useI18n } from '../i18n/I18nProvider'
import { EmptyState, ErrorState, PageHeader, Panel, Pill, Spinner } from '../ui/primitives'
import { DataTable } from '../ui/DataTable'
import type { Column } from '../ui/DataTable'
import { formatRelative } from '../lib/format'
import { NameSearch, matchesName, useNameQuery } from '../ui/NameSearch'
import { useConfirm } from '../ui/Confirm'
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
  const confirm = useConfirm()
  const [query] = useNameQuery()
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
    const yes = await confirm({
      title: t('confirm.delete.title', { name: dashboard.name }),
      body: t('dashboard.delete.body'),
      confirmLabel: t('dashboard.delete'),
      tone: 'danger',
    })
    if (!yes) return
    try {
      await deleteDashboard(dashboard.id)
      dashboards.reload()
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : t('dashboard.error.delete'))
    }
  }

  const rows = dashboards.data?.dashboards ?? []
  const shown = rows.filter((dashboard) => matchesName(query, dashboard.name, dashboard.description))

  const columns: Column<Dashboard>[] = [
    {
      key: 'name',
      header: t('dashboard.name'),
      compare: (a, b) => a.name.localeCompare(b.name),
      render: (dashboard) => (
        <span className="dashboard-list__title">
          <span className="dashboard-list__name">{dashboard.name}</span>
          {(dashboard.description || dashboard.team_id) && (
            <span className="cell-sub">
              {[dashboard.description, dashboard.team_id ? t('dashboard.shared') : ''].filter(Boolean).join(' · ')}
            </span>
          )}
        </span>
      ),
    },
    {
      key: 'panels',
      header: t('dashboard.col.panels'),
      align: 'right',
      compare: (a, b) => (a.panels ?? []).length - (b.panels ?? []).length,
      render: (dashboard) => tn('dashboard.panelCount', (dashboard.panels ?? []).length),
    },
    { key: 'window', header: t('dashboard.window'), render: (dashboard) => <Pill>{dashboard.window}</Pill> },
    {
      key: 'updated',
      header: t('dashboard.col.updated'),
      align: 'right',
      compare: (a, b) => Date.parse(a.updated_at) - Date.parse(b.updated_at),
      render: (dashboard) => <span className="cell-sub">{formatRelative(dashboard.updated_at)}</span>,
    },
    {
      key: 'actions',
      header: <span className="visually-hidden">{t('dashboard.delete')}</span>,
      align: 'right',
      render: (dashboard) => (
        <button
          type="button"
          className="button button-danger dashboard-list__delete"
          // The row is a link; a delete that also opened the dashboard would
          // be two things at once.
          onClick={(event) => {
            event.stopPropagation()
            void remove(dashboard)
          }}
        >
          {t('dashboard.delete')}
        </button>
      ),
    },
  ]

  return (
    <div className="dashboard-page">
      <PageHeader
        title={t('nav.dashboards')}
        actions={
          <div className="dashboard-create">
            {/* The label is for a screen reader; on screen the field says what
                goes in it, so the field and its button sit on one line beside
                the title rather than a caption hanging over a bare box. */}
            <label>
              <span className="visually-hidden">{t('dashboard.name')}</span>
              <input
                placeholder={t('dashboard.name')}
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

      {/* Only a list that was read can be empty: under a failed read this
          said "no dashboard yet" about dashboards it never saw. */}
      {!dashboards.loading && !dashboards.error && rows.length === 0 && <EmptyState title={t('dashboard.empty.list')} />}

      {rows.length > 0 && (
        <Panel title={t('dashboard.yours')} actions={<NameSearch />} flush>
          {/* No initial sort: the API's order (own first, then shared) is
              the order, and a header click is the reader's choice to change it. */}
          <DataTable
            caption={t('dashboard.yours')}
            columns={columns}
            rows={shown}
            empty={t('list.filter.none')}
            rowKey={(dashboard) => String(dashboard.id)}
            rowHref={(dashboard) => `/dashboards/${dashboard.id}`}
            linkLabel={(dashboard) => dashboard.name}
          />
        </Panel>
      )}
    </div>
  )
}
