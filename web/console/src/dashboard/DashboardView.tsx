import { useEffect } from 'react'
import { Link, useParams } from 'react-router'

import { getDashboard } from '../lib/api'
import type { Dashboard } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useQueryState, useWindowResolver } from '../state/query'
import { useI18n } from '../i18n/I18nProvider'
import { ErrorState, EmptyState, PageHeader, Spinner } from '../ui/primitives'
import { PanelCard } from './PanelCard'
import './dashboard.css'

/*
 * A dashboard, read.
 *
 * The screen is drawn from the stored definition alone — the panels, their
 * order and their spans — so a reload produces exactly what was saved. That is
 * the property the builder is judged on: a layout that lives in component
 * state is a layout that is lost the first time somebody presses F5.
 */

export function DashboardView() {
  const { t } = useI18n()
  const { id } = useParams()
  const dashboardID = Number(id)
  const { setRangeId } = useQueryState()
  const resolveWindow = useWindowResolver()

  const dashboard = useResource<Dashboard>(
    (signal) => getDashboard(dashboardID, signal),
    [dashboardID],
  )

  // The stored window is a default, not a lock: it is pushed into the shell
  // once when the dashboard opens, and the picker owns it from then on.
  const storedWindow = dashboard.data?.window
  useEffect(() => {
    if (storedWindow) setRangeId(storedWindow)
  }, [storedWindow, setRangeId])

  if (dashboard.loading) return <Spinner label={t('common.loading')} />
  if (dashboard.error) return <ErrorState error={dashboard.error} onRetry={dashboard.reload} />
  if (!dashboard.data) return null

  const window = resolveWindow()
  const panels = dashboard.data.panels ?? []

  return (
    <div className="dashboard-page">
      <PageHeader
        title={dashboard.data.name}
        meta={dashboard.data.description || undefined}
        actions={
          <Link className="button" to={`/dashboards/${dashboardID}/edit`}>
            {t('dashboard.edit')}
          </Link>
        }
      />

      {panels.length === 0 ? (
        <EmptyState
          title={t('dashboard.empty.panels')}
          hint={<Link to={`/dashboards/${dashboardID}/edit`}>{t('dashboard.addPanel')}</Link>}
        />
      ) : (
        <div className="dashboard-grid">
          {panels.map((panel) => (
            <div key={panel.id || panel.position} className="dashboard-cell" data-span={panel.span}>
              <PanelCard panel={panel} window={window} />
            </div>
          ))}
        </div>
      )}
    </div>
  )
}
