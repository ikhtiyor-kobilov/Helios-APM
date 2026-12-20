import { useEffect, useMemo, useState } from 'react'
import type { FormEvent } from 'react'
import { useNavigate, useParams, useSearchParams } from 'react-router'

import { useAuth } from '../auth/AuthProvider'
import { useResource } from '../hooks/useResource'
import { useI18n } from '../i18n/I18nProvider'
import { ApiError, createDashboard, deleteDashboard, getDashboard, getMetricNames, updateDashboard } from '../lib/api'
import type { Dashboard, DashboardPanel, RedSignal } from '../lib/api'
import { useQueryState } from '../state/query'
import { useConfirm } from '../ui/Confirm'
import { SelectField } from '../ui/Field'
import { Switch } from '../ui/Switch'
import { useToast } from '../ui/Toast'
import { EmptyState, ErrorState, PageHeader, Panel, Pill, Spinner } from '../ui/primitives'
import { PanelChart, panelTitle } from './PanelChart'
import { movePanel } from './panels'

import './dashboards.css'

/*
 * One dashboard: its charts on the console's window, two to a row unless a
 * panel is wide. Its owner edits it in place (?edit=1): the panels in the
 * order they are drawn, each moved, widened or removed, and new ones added
 * below — then saved together, so a half-built dashboard is never what a
 * colleague opens. Anybody else may copy it to make their own.
 */
export function DashboardView() {
  const { t } = useI18n()
  const { id } = useParams()
  const [params, setParams] = useSearchParams()
  const navigate = useNavigate()
  const { principal } = useAuth()
  const toast = useToast()
  const confirm = useConfirm()
  const loaded = useResource((signal) => getDashboard(Number(id), signal), [id])
  const [draft, setDraft] = useState<Dashboard | null>(null)
  const [busy, setBusy] = useState(false)

  const dashboard = loaded.data
  const own = dashboard !== undefined && dashboard !== null && dashboard.owner_id === principal?.user?.id
  const editing = own && params.get('edit') === '1'

  // A fresh draft each time editing starts, from what is saved.
  useEffect(() => {
    setDraft(editing && dashboard ? structuredClone(dashboard) : null)
  }, [editing, dashboard])

  const setEdit = (on: boolean) =>
    setParams(
      (current) => {
        const next = new URLSearchParams(current)
        if (on) next.set('edit', '1')
        else next.delete('edit')
        return next
      },
      { replace: true },
    )

  async function save(event: FormEvent) {
    event.preventDefault()
    if (!draft) return
    setBusy(true)
    try {
      await updateDashboard(draft.id, { name: draft.name, panels: draft.panels, shared: draft.shared })
      loaded.reload()
      setEdit(false)
      toast.ok(t('dashboards.saved'))
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('dashboards.failed'))
    } finally {
      setBusy(false)
    }
  }

  async function remove() {
    if (!dashboard) return
    const yes = await confirm({
      title: t('dashboards.delete.title', { name: dashboard.name }),
      body: t('dashboards.delete.body'),
      confirmLabel: t('dashboards.delete'),
    })
    if (!yes) return
    try {
      await deleteDashboard(dashboard.id)
      navigate('/dashboards')
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('dashboards.failed'))
    }
  }

  async function copy() {
    if (!dashboard) return
    try {
      const made = await createDashboard({ name: t('dashboards.copyName', { name: dashboard.name }), panels: dashboard.panels, shared: false })
      navigate(`/dashboards/${made.id}`)
      toast.ok(t('dashboards.copied'))
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('dashboards.failed'))
    }
  }

  if (loaded.error) return <ErrorState error={loaded.error} onRetry={loaded.reload} />
  if (!dashboard) return <Spinner />

  const panels = draft?.panels ?? dashboard.panels
  const setPanels = (next: DashboardPanel[]) => draft && setDraft({ ...draft, panels: next })

  return (
    <div className="page dashboards">
      <PageHeader
        title={dashboard.name}
        meta={
          <>
            {!own && <span>{dashboard.owner}</span>}
            {dashboard.shared && <Pill>{t('dashboards.shared')}</Pill>}
          </>
        }
        actions={
          own ? (
            !editing && (
              <button type="button" className="button" onClick={() => setEdit(true)}>
                {t('dashboards.edit')}
              </button>
            )
          ) : (
            <button type="button" className="button" onClick={() => void copy()}>
              {t('dashboards.copy')}
            </button>
          )
        }
      />

      {editing && draft && (
        <form data-guard className="dashboard-editor" onSubmit={(event) => void save(event)}>
          <div className="dashboard-editor-row">
            <label className="field field-stacked">
              <span className="field-label">{t('dashboards.name')}</span>
              <input required maxLength={80} value={draft.name} onChange={(event) => setDraft({ ...draft, name: event.target.value })} />
            </label>
            <Switch label={t('dashboards.share')} hint={t('dashboards.share.hint')} checked={draft.shared} onChange={(on) => setDraft({ ...draft, shared: on })} />
          </div>
          <AddPanel onAdd={(panel) => setPanels([...draft.panels, panel])} full={draft.panels.length >= 24} />
          <div className="dashboard-editor-actions">
            <button type="submit" className="button button-primary" disabled={busy}>
              {busy ? t('dashboards.saving') : t('dashboards.save')}
            </button>
            <button type="button" className="button" onClick={() => setEdit(false)}>
              {t('incidents.cancel')}
            </button>
            <button type="button" className="button button-danger" onClick={() => void remove()}>
              {t('dashboards.delete')}
            </button>
          </div>
        </form>
      )}

      {panels.length === 0 ? (
        <EmptyState
          title={t('dashboards.empty')}
          hint={own ? t('dashboards.empty.hint') : undefined}
          action={
            own && !editing ? (
              <button type="button" className="button button-primary" onClick={() => setEdit(true)}>
                {t('dashboards.edit')}
              </button>
            ) : undefined
          }
        />
      ) : (
        <div className="dashboard-grid">
          {panels.map((panel, index) => (
            <Panel
              key={`${index}-${panel.kind}-${panel.service}-${panel.signal}-${panel.metric}`}
              className={panel.wide ? 'dashboard-panel is-wide' : 'dashboard-panel'}
              actions={
                editing ? (
                  <PanelTools
                    title={panelTitle(t, panel)}
                    first={index === 0}
                    last={index === panels.length - 1}
                    wide={!!panel.wide}
                    onMove={(by) => setPanels(movePanel(panels, index, by))}
                    onWide={() => setPanels(panels.map((p, i) => (i === index ? { ...p, wide: !p.wide } : p)))}
                    onRemove={() => setPanels(panels.filter((_, i) => i !== index))}
                  />
                ) : undefined
              }
            >
              <PanelChart panel={panel} />
            </Panel>
          ))}
        </div>
      )}
    </div>
  )
}

function PanelTools({
  title,
  first,
  last,
  wide,
  onMove,
  onWide,
  onRemove,
}: {
  title: string
  first: boolean
  last: boolean
  wide: boolean
  onMove: (by: -1 | 1) => void
  onWide: () => void
  onRemove: () => void
}) {
  const t = useI18n().t
  return (
    <div className="dashboard-panel-tools">
      <button type="button" className="button" disabled={first} onClick={() => onMove(-1)} aria-label={t('dashboards.panel.up', { title })}>
        ↑
      </button>
      <button type="button" className="button" disabled={last} onClick={() => onMove(1)} aria-label={t('dashboards.panel.down', { title })}>
        ↓
      </button>
      <button type="button" className="button" aria-pressed={wide} onClick={onWide} aria-label={t('dashboards.panel.wide', { title })} title={t('dashboards.panel.wide', { title })}>
        ↔
      </button>
      <button type="button" className="button" onClick={onRemove} aria-label={t('dashboards.panel.remove', { title })} title={t('dashboards.panel.remove', { title })}>
        ×
      </button>
    </div>
  )
}

type Choice = RedSignal | 'metric'

/** A new panel: what to chart, of which service, and an optional title. */
function AddPanel({ onAdd, full }: { onAdd: (panel: DashboardPanel) => void; full: boolean }) {
  const { t } = useI18n()
  const { services } = useQueryState()
  const [choice, setChoice] = useState<Choice>('rate')
  const [service, setService] = useState('')
  const [metric, setMetric] = useState('')
  const [agg, setAgg] = useState('avg')
  const [title, setTitle] = useState('')

  const names = useMemo(() => (services.data?.services ?? []).map((s) => s.name).sort(), [services.data])
  const metrics = useResource(
    (signal) => (choice === 'metric' ? getMetricNames({ ...(service ? { service } : {}), limit: 500 }, signal).catch(() => null) : Promise.resolve(null)),
    [choice, service],
  )

  function add() {
    if (choice === 'metric' && !metric.trim()) return
    const panel: DashboardPanel =
      choice === 'metric'
        ? { kind: 'metric', metric: metric.trim(), agg, ...(service ? { service } : {}) }
        : { kind: 'red', signal: choice, ...(service ? { service } : {}) }
    onAdd(title.trim() ? { ...panel, title: title.trim() } : panel)
    setTitle('')
    setMetric('')
  }

  return (
    <fieldset className="dashboard-add" disabled={full}>
      <legend>{full ? t('dashboards.add.full') : t('dashboards.add')}</legend>
      <SelectField
        layout="stacked"
        label={t('dashboards.add.what')}
        value={choice}
        onChange={(value) => setChoice(value as Choice)}
        options={[
          { value: 'rate', label: t('dashboards.signal.rate') },
          { value: 'errors', label: t('dashboards.signal.errors') },
          { value: 'latency', label: t('dashboards.signal.latency') },
          { value: 'metric', label: t('dashboards.add.metric') },
        ]}
      />
      <SelectField
        layout="stacked"
        label={t('common.service')}
        value={service}
        onChange={setService}
        options={[{ value: '', label: t('dashboards.allServices') }, ...names.map((name) => ({ value: name, label: name }))]}
      />
      {choice === 'metric' && (
        <>
          {(metrics.data?.names ?? []).length > 0 ? (
            <SelectField
              layout="stacked"
              label={t('dashboards.add.metricName')}
              value={metric}
              onChange={setMetric}
              searchable
              wide
              empty={t('dashboards.add.metricPick')}
              options={(metrics.data?.names ?? []).map((name) => ({ value: name, label: name }))}
            />
          ) : (
            <label className="field field-stacked">
              <span className="field-label">{t('dashboards.add.metricName')}</span>
              <input value={metric} onChange={(event) => setMetric(event.target.value)} />
            </label>
          )}
          <SelectField
            layout="stacked"
            label={t('dashboards.add.agg')}
            value={agg}
            onChange={setAgg}
            options={['avg', 'sum', 'min', 'max'].map((value) => ({ value, label: t(`dashboards.agg.${value}`) }))}
          />
        </>
      )}
      <label className="field field-stacked">
        <span className="field-label">{t('dashboards.add.title')}</span>
        <input maxLength={120} value={title} onChange={(event) => setTitle(event.target.value)} />
      </label>
      <button type="button" className="button" onClick={add} disabled={choice === 'metric' && !metric.trim()}>
        {t('dashboards.add.button')}
      </button>
    </fieldset>
  )
}
