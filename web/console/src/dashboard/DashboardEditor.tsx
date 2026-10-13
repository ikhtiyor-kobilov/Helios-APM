import { useEffect, useRef, useState } from 'react'
import { useNavigate, useParams } from 'react-router'

import { ApiError, getDashboard, getPanelSources, updateDashboard } from '../lib/api'
import type { Dashboard, DashboardPanel, PanelInput, PanelKind, PanelSource } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useI18n } from '../i18n/I18nProvider'
import { RANGE_PRESETS } from '../lib/timeRange'
import { ErrorState, PageHeader, Panel, Spinner } from '../ui/primitives'
import { SelectField } from '../ui/Field'
import { FALLBACK_CHARTS, PARAM_CHOICES, measuresFor } from './panels'
import { Select } from '../ui/Select'
import './dashboard.css'

/*
 * The editor.
 *
 * The panel form is built from the API's own catalogue of sources — which
 * parameters each takes, and which charts it can be drawn as — rather than from
 * a copy of that list kept here. Two copies of a closed set drift, and the copy
 * that drifts is the one that produces a 400 nobody can explain.
 *
 * Order is a pair of move buttons rather than drag-and-drop. Dragging is nicer
 * with a mouse and unusable without one, and the layouts people actually build
 * are three or four panels deep.
 */

/*
 * A panel carries a key of the editor's own.
 *
 * The list is reordered and deleted from, so keying by the array index made
 * React keep the DOM where it was and swap the props underneath it: the Move
 * up button the focus was on stopped belonging to the panel it had just moved,
 * and a second press moved a different panel. The server's id cannot do the
 * job either — a panel that has not been saved yet has an id of 0, and several
 * unsaved panels all have the same one.
 */
type DraftPanel = DashboardPanel & {
  /** Client-side only; `save` sends a whitelist and never includes it. */
  key: string
}

interface Draft extends Omit<Dashboard, 'panels'> {
  panels: DraftPanel[]
}

/** The column widths offered. A free pixel grid does not survive a narrow
 *  screen; these are the three shapes a row is ever made of. */
const SPANS = [
  { value: 12, key: 'dashboard.span.full' },
  { value: 6, key: 'dashboard.span.half' },
  { value: 4, key: 'dashboard.span.third' },
]

export function DashboardEditor() {
  const { t } = useI18n()
  const navigate = useNavigate()
  const { id } = useParams()
  const dashboardID = Number(id)

  const loaded = useResource<Dashboard>((signal) => getDashboard(dashboardID, signal), [dashboardID])
  const sources = useResource<{ sources: PanelSource[] }>((signal) => getPanelSources(signal), [])

  const [draft, setDraft] = useState<Draft | null>(null)
  const nextKey = useRef(0)
  const [error, setError] = useState<string | null>(null)
  const [saved, setSaved] = useState(false)

  // The draft is seeded once from the server's answer. Re-seeding on every
  // reload would throw away edits in progress the moment a poll landed.
  useEffect(() => {
    if (loaded.data && !draft) {
      setDraft({
        ...loaded.data,
        panels: loaded.data.panels.map((panel) => ({ ...panel, key: `p${nextKey.current++}` })),
      })
    }
  }, [loaded.data, draft])

  if (loaded.loading || !draft) return <Spinner label={t('common.loading')} />
  if (loaded.error) return <ErrorState error={loaded.error} onRetry={loaded.reload} />

  const catalogue = sources.data?.sources ?? []
  const kinds: PanelKind[] = catalogue.length
    ? catalogue.map((source) => source.kind)
    : (Object.keys(FALLBACK_CHARTS) as PanelKind[])

  const chartsFor = (kind: PanelKind) =>
    catalogue.find((source) => source.kind === kind)?.charts ?? FALLBACK_CHARTS[kind] ?? []

  const paramsFor = (kind: PanelKind) => {
    const source = catalogue.find((entry) => entry.kind === kind)
    if (!source) return { required: [] as string[], optional: [] as string[] }
    return { required: source.required, optional: source.optional }
  }

  function edit(next: Partial<Draft>) {
    setDraft((current) => (current ? { ...current, ...next } : current))
    setSaved(false)
  }

  function editPanel(index: number, next: Partial<Dashboard['panels'][number]>) {
    setDraft((current) => {
      if (!current) return current
      const panels = current.panels.map((panel, at) => (at === index ? { ...panel, ...next } : panel))
      return { ...current, panels }
    })
    setSaved(false)
  }

  function addPanel() {
    const kind = kinds[0]
    setDraft((current) => {
      if (!current) return current
      return {
        ...current,
        panels: [
          ...current.panels,
          {
            id: 0,
            position: current.panels.length,
            title: '',
            kind,
            params: {},
            chart: chartsFor(kind)[0] ?? 'line',
            span: 12,
            key: `p${nextKey.current++}`,
          },
        ],
      }
    })
    setSaved(false)
  }

  function removePanel(index: number) {
    setDraft((current) =>
      current ? { ...current, panels: current.panels.filter((_, at) => at !== index) } : current,
    )
    setSaved(false)
  }

  function movePanel(index: number, by: number) {
    const to = index + by
    setDraft((current) => {
      if (!current || to < 0 || to >= current.panels.length) return current
      const panels = [...current.panels]
      const [moved] = panels.splice(index, 1)
      panels.splice(to, 0, moved)
      return { ...current, panels }
    })
    setSaved(false)
  }

  async function save() {
    if (!draft) return
    // Positions are not sent: the API renumbers from the order of the list, so
    // the array itself is the statement of order and there is nothing to keep
    // in step.
    const panels: PanelInput[] = draft.panels.map((panel) => ({
      title: panel.title,
      kind: panel.kind,
      params: panel.params,
      chart: panel.chart,
      span: panel.span,
    }))
    try {
      await updateDashboard(draft.id, {
        name: draft.name,
        description: draft.description,
        window: draft.window,
        panels,
      })
      setSaved(true)
      setError(null)
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : t('dashboard.error.save'))
    }
  }

  return (
    <div className="dashboard-page">
      <PageHeader
        title={t('dashboard.editing', { name: draft.name })}
        actions={
          <div className="dashboard-actions">
            <button type="button" className="button" onClick={() => navigate(`/dashboards/${draft.id}`)}>
              {t('dashboard.done')}
            </button>
            <button type="button" className="button button-primary" onClick={() => void save()}>
              {t('dashboard.save')}
            </button>
          </div>
        }
      />

      {error && (
        <p className="dashboard-error" role="alert">
          {error}
        </p>
      )}
      {saved && <p className="dashboard-saved">{t('dashboard.saved')}</p>}

      <Panel title={t('dashboard.settings')}>
        <div className="dashboard-form">
          <label>
            <span>{t('dashboard.name')}</span>
            <input value={draft.name} onChange={(event) => edit({ name: event.target.value })} />
          </label>
          <label>
            <span>{t('dashboard.description')}</span>
            <input
              value={draft.description}
              onChange={(event) => edit({ description: event.target.value })}
            />
          </label>
          <SelectField
            layout="stacked"
            label={t('dashboard.window')}
            value={draft.window}
            onChange={(value) => edit({ window: value })}
            options={RANGE_PRESETS.map((preset) => ({ value: preset.id, label: preset.label }))}
          />
        </div>
      </Panel>

      <Panel
        title={t('dashboard.panels')}
        actions={
          <button type="button" className="button" onClick={addPanel}>
            {t('dashboard.addPanel')}
          </button>
        }
      >
        {draft.panels.length === 0 && <p className="dashboard-hint">{t('dashboard.empty.panels')}</p>}

        <ol className="dashboard-editor">
          {draft.panels.map((panel, index) => {
            const { required, optional } = paramsFor(panel.kind)
            return (
              <li key={panel.key} className="dashboard-editor__panel">
                <div className="dashboard-form">
                  <label>
                    <span>{t('dashboard.panel.title')}</span>
                    <input
                      value={panel.title}
                      placeholder={t(`dashboard.kind.${panel.kind}`)}
                      onChange={(event) => editPanel(index, { title: event.target.value })}
                    />
                  </label>

                  <SelectField
                    layout="stacked"
                    label={t('dashboard.panel.source')}
                    value={panel.kind}
                    onChange={(value) => {
                      const kind = value as PanelKind
                      // The parameters belong to the old source, and a chart
                      // the new one cannot draw is a 400 on save: changing
                      // the source starts the panel again.
                      editPanel(index, { kind, params: {}, chart: chartsFor(kind)[0] ?? 'line' })
                    }}
                    options={kinds.map((kind) => ({
                      value: kind,
                      label: t(`dashboard.kind.${kind}`),
                    }))}
                  />

                  <SelectField
                    layout="stacked"
                    label={t('dashboard.panel.chart')}
                    value={panel.chart}
                    onChange={(value) => editPanel(index, { chart: value })}
                    options={chartsFor(panel.kind).map((chart) => ({
                      value: chart,
                      label: t(`dashboard.chart.${chart}`),
                    }))}
                  />

                  <SelectField
                    layout="stacked"
                    label={t('dashboard.panel.width')}
                    value={String(panel.span)}
                    onChange={(value) => editPanel(index, { span: Number(value) })}
                    options={SPANS.map((span) => ({
                      value: String(span.value),
                      label: t(span.key),
                    }))}
                  />

                  {[...required, ...optional].map((key) => (
                    <label key={key}>
                      <span>
                        {t(`dashboard.param.${key}`)}
                        {required.includes(key) ? ' *' : ''}
                      </span>
                      {PARAM_CHOICES[key] ? (
                        <Select
                          label={t(`dashboard.param.${key}`)}
                          value={panel.params[key] ?? ''}
                          onChange={(value) => {
                            const params = { ...panel.params }
                            if (value) params[key] = value
                            else delete params[key]
                            editPanel(index, { params })
                          }}
                          options={[
                            { value: '', label: t('dashboard.choice.default') },
                            ...(key === 'measure' ? measuresFor(panel.kind) : PARAM_CHOICES[key]!).map((value) => ({
                              value,
                              label: t(`dashboard.choice.${key}.${value}`),
                            })),
                          ]}
                        />
                      ) : (
                        <input
                          value={panel.params[key] ?? ''}
                          placeholder={key === 'services' ? 'gateway,orders' : undefined}
                          onChange={(event) => {
                            const params = { ...panel.params }
                            // An empty box is an absent parameter, not an empty
                            // filter: the API would reject `service=` as a
                            // filter matching nothing.
                            if (event.target.value) params[key] = event.target.value
                            else delete params[key]
                            editPanel(index, { params })
                          }}
                        />
                      )}
                    </label>
                  ))}
                </div>

                <div className="dashboard-editor__actions">
                  <button
                    type="button"
                    className="button"
                    onClick={() => movePanel(index, -1)}
                    disabled={index === 0}
                    aria-label={t('dashboard.moveUp')}
                  >
                    ↑
                  </button>
                  <button
                    type="button"
                    className="button"
                    onClick={() => movePanel(index, 1)}
                    disabled={index === draft.panels.length - 1}
                    aria-label={t('dashboard.moveDown')}
                  >
                    ↓
                  </button>
                  <button type="button" className="button" onClick={() => removePanel(index)}>
                    {t('dashboard.removePanel')}
                  </button>
                </div>
              </li>
            )
          })}
        </ol>
      </Panel>
    </div>
  )
}
