import { useEffect, useId, useMemo, useState } from 'react'
import { useLocation, useSearchParams } from 'react-router'

import { getTraces } from '../lib/api'
import type { TracesResponse, TraceSummary } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useAppWindowResolver, useQueryState } from '../state/query'
import { DataTable } from '../ui/DataTable'
import { TraceScatter } from '../charts/TraceScatter'
import { SelectField } from '../ui/Field'
import type { Column } from '../ui/DataTable'
import { SavedSearches } from '../shell/SavedSearches'
import { EmptyState, ErrorState, PageHeader, Panel, Pill, Spinner } from '../ui/primitives'
import { formatClock, formatCount, formatDurationNs, shortId } from '../lib/format'
import { SamplingNote } from '../ui/SamplingNote'
import { useT } from '../i18n/I18nProvider'
import './routes.css'
import { WidenRange } from '../ui/WidenRange'

/*
 * The trace list.
 *
 * Filters live in the URL for the same reason the window does: the useful
 * artefact of a search during an incident is the link to it. A row opens the
 * waterfall for that trace, carrying the window with it.
 */

const LIMITS = [50, 100, 200, 500]

export function Traces() {
  const t = useT()
  const resolveWindow = useAppWindowResolver()
  const { range, env, app, refresh, services } = useQueryState()
  const [params, setParams] = useSearchParams()
  const { search } = useLocation()

  const service = params.get('service') ?? ''
  // One endpoint of that service: how the map's API list opens "its traces".
  const operation = params.get('operation') ?? ''
  const status = (params.get('status') ?? '') as 'error' | 'ok' | ''
  const limit = Number(params.get('limit')) || 100
  // Which traces fill the limit. Slowest by default: the table opens sorted by
  // duration, and sorting the newest hundred by duration on a busy hour shows
  // the slowest of the last two minutes, not of the window.
  const order: 'duration' | 'recent' = params.get('order') === 'recent' ? 'recent' : 'duration'
  // One search box: `key=value` is an exact attribute filter (spans link
  // here with one), anything else is words found anywhere in a span's text.
  const attr = params.get('attr') ?? ''
  const q = params.get('q') ?? ''
  const [draft, setDraft] = useState(attr || q)
  const attrID = useId()
  useEffect(() => setDraft(attr || q), [attr, q])

  const traces = useResource<TracesResponse>(
    (signal) =>
      getTraces(
        {
          ...resolveWindow(),
          ...(service ? { service } : {}),
          ...(operation ? { operation } : {}),
          ...(status ? { status } : {}),
          ...(attr ? { attr } : {}),
          ...(q ? { q } : {}),
          ...(order === 'duration' ? { order } : {}),
          limit,
        },
        signal,
      ),
    [range.id, env, app, service, operation, status, attr, q, order, limit],
    refresh.ms,
  )

  const setParam = (key: string, value: string) => {
    setParams(
      (previous) => {
        const next = new URLSearchParams(previous)
        if (value) next.set(key, value)
        else next.delete(key)
        return next
      },
      { replace: true },
    )
  }

  const rows = traces.data?.traces ?? []
  const serviceNames = useMemo(
    () => (services.data?.services ?? []).map((s) => s.name).sort(),
    [services.data],
  )

  const columns: Column<TraceSummary>[] = [
    {
      key: 'start',
      header: t('traces.column.started'),
      numeric: true,
      compare: (a, b) => Date.parse(a.start) - Date.parse(b.start),
      render: (row) => formatClock(row.start),
    },
    {
      key: 'root',
      grow: true,
      header: t('traces.column.root'),
      compare: (a, b) => a.root_service.localeCompare(b.root_service),
      render: (row) => (
        <span className="cell-service">
          <span className="cell-name">{row.root_service || t('traces.rootHidden')}</span>
          <span className="cell-sub">{row.root_operation}</span>
        </span>
      ),
    },
    {
      key: 'duration',
      header: t('traces.column.duration'),
      numeric: true,
      align: 'right',
      compare: (a, b) => a.duration_ns - b.duration_ns,
      magnitude: (row) => row.duration_ns,
      magnitudeColor: (row) => (row.error_count > 0 ? 'var(--error)' : undefined),
      render: (row) => formatDurationNs(row.duration_ns),
    },
    {
      key: 'spans',
      drop: 2,
      header: t('traces.column.spans'),
      numeric: true,
      align: 'right',
      compare: (a, b) => a.span_count - b.span_count,
      render: (row) => formatCount(row.span_count),
    },
    {
      key: 'errors',
      header: t('traces.column.errors'),
      numeric: true,
      align: 'right',
      compare: (a, b) => a.error_count - b.error_count,
      render: (row) =>
        row.error_count > 0 ? (
          <span className="cell-bad">{formatCount(row.error_count)}</span>
        ) : (
          <span className="cell-sub">0</span>
        ),
    },
    {
      key: 'services',
      drop: 1,
      header: t('traces.column.services'),
      render: (row) => (
        <span className="cell-tags">
          {(row.services ?? []).slice(0, 4).map((name) => (
            <Pill key={name}>{name}</Pill>
          ))}
          {(row.services?.length ?? 0) > 4 && (
            <span className="cell-sub">+{(row.services?.length ?? 0) - 4}</span>
          )}
        </span>
      ),
    },
    {
      key: 'id',
      header: t('traces.column.trace'),
      numeric: true,
      align: 'right',
      render: (row) => (
        <span className="cell-sub" title={row.trace_id}>
          {shortId(row.trace_id, 12)}
        </span>
      ),
    },
  ]

  return (
    <>
      <PageHeader
        title={t('traces.title')}
        meta={
          <>
            <span>{range.label.toLowerCase()}</span>
            {env && <Pill>{env}</Pill>}
            {traces.data && <span>{t('common.shown', { count: rows.length })}</span>}
          </>
        }
        actions={<SavedSearches path="/traces" />}
      />
      <SamplingNote />

      <Panel
        title={t('common.filters')}
        actions={
          <button type="button" className="button" onClick={traces.reload} disabled={traces.refreshing}>
            {traces.refreshing ? t('common.refreshing') : t('common.refresh')}
          </button>
        }
      >
        <div className="filter-row">
          <SelectField
            label={t('common.service')}
            value={service}
            onChange={(value) => setParam('service', value)}
            options={[
              { value: '', label: t('common.any') },
              ...serviceNames.map((name) => ({ value: name, label: name })),
            ]}
          />

          <SelectField
            label={t('common.status')}
            value={status}
            onChange={(value) => setParam('status', value)}
            options={[
              { value: '', label: t('common.any') },
              { value: 'error', label: t('traces.status.errors') },
              { value: 'ok', label: t('traces.status.ok') },
            ]}
          />

          <form
            className="field field-inline"
            onSubmit={(e) => {
              e.preventDefault()
              const value = draft.trim()
              const exact = /^[\w.-]+=/.test(value)
              setParams(
                (previous) => {
                  const next = new URLSearchParams(previous)
                  next.delete('attr')
                  next.delete('q')
                  if (value) next.set(exact ? 'attr' : 'q', value)
                  return next
                },
                { replace: true },
              )
            }}
          >
            <label className="field-label" htmlFor={attrID}>
              {t('traces.attr')}
            </label>
            <input
              id={attrID}
              type="search"
              value={draft}
              placeholder={t('traces.search.placeholder')}
              onChange={(e) => setDraft(e.target.value)}
            />
          </form>

          {operation && (
            <span className="filter-chip">
              <span className="field-label">{t('traces.operation')}</span>
              <code>{operation}</code>
              <button type="button" onClick={() => setParam('operation', '')} aria-label={t('traces.operation.clear')}>
                ×
              </button>
            </span>
          )}

          <SelectField
            label={t('traces.order')}
            value={order}
            onChange={(value) => setParam('order', value === 'recent' ? 'recent' : '')}
            options={[
              { value: 'duration', label: t('traces.order.slowest') },
              { value: 'recent', label: t('traces.order.newest') },
            ]}
          />

          <SelectField
            label={t('common.limit')}
            value={String(limit)}
            onChange={(value) => setParam('limit', value)}
            options={LIMITS.map((value) => ({ value: String(value), label: String(value) }))}
          />
        </div>
      </Panel>

      <Panel title={t('traces.matching')} flush>
        {traces.loading ? (
          <Spinner label={t('traces.loading')} />
        ) : traces.error ? (
          <ErrorState error={traces.error} onRetry={traces.reload} />
        ) : rows.length === 0 ? (
          <EmptyState title={t('empty.traces.title')} hint={t('empty.traces.hint')} action={<WidenRange />} />
        ) : (
          <>
            {traces.data?.range && (
              <div className="traces-scatter">
                <TraceScatter traces={rows} from={traces.data.range.from} to={traces.data.range.to} search={search} />
              </div>
            )}
            <DataTable
              // Re-mounted on a new order, so the table opens sorted the way
              // the list was cut.
              key={order}
              caption={t('traces.caption')}
              columns={columns}
              rows={rows}
              rowKey={(row) => row.trace_id}
              initialSort={{ key: order === 'recent' ? 'start' : 'duration', direction: 'desc' }}
              // Comparing traces means having several open at once, which a
              // click handler on a `<tr>` cannot do.
              rowHref={(row) => `/traces/${row.trace_id}${search}`}
              linkLabel={(row) => t('traces.link', { id: row.trace_id })}
            />
          </>
        )}
      </Panel>
    </>
  )
}
