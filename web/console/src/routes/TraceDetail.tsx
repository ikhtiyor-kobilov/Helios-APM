import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Link, useLocation, useParams, useSearchParams } from 'react-router'

import { ApiError, getTrace } from '../lib/api'
import type { SpanFailure, Trace, TraceSpan } from '../lib/api'
import { failureSearch, problemHref } from '../problem/problemLink'
import { shownPlace } from '../analysis/failureText'
import { FailureMessage } from '../analysis/ErrorLocation'
import { useWindowResolver } from '../state/query'
import { useResource } from '../hooks/useResource'
import { useI18n, useT } from '../i18n/I18nProvider'
import { useSay } from '../i18n/phrase'
import { buildWaterfall, completeness, visibleRows } from '../trace/waterfall'
import type { WaterfallRow } from '../trace/waterfall'
import { serviceColors } from '../trace/colors'
import { EmptyState, ErrorState, PageHeader, Panel, Pill, Spinner, Stat } from '../ui/primitives'
import { TraceLogs } from '../trace/TraceLogs'
import { TraceReplay } from '../trace/TraceReplay'
import { phaseAt } from '../trace/replay'
import { linkTarget, linkedTo, traceLinks } from '../trace/links'
import type { TraceLinks as Links } from '../trace/links'
import { TraceLinks } from '../trace/TraceLinks'
import { ROW_HEIGHT, useRowWindow, useScrollToRow } from '../trace/rowWindow'
import { formatClock, formatCount, formatDurationNs, formatPercent } from '../lib/format'
import './trace.css'
import { CodeBlock } from '../ui/CodeBlock'
import { CallGraphView } from '../trace/CallGraphView'

/*
 * One trace, as a waterfall.
 *
 * The bar is the whole point: a list of durations tells you which span was
 * slow, and only the layout tells you whether the slow span was waiting on a
 * child or working. Depth is indentation, time is horizontal, and the two
 * together are the explanation.
 *
 * The selected span lives in the URL next to the trace id, so the link someone
 * pastes into an incident channel opens on the span they were looking at.
 */

const RULER_TICKS = 4

/** Past this many rows only the ones on screen are drawn (trace/rowWindow). */
const WINDOW_AT = 300

export function TraceDetail() {
  const t = useT()
  const { tn } = useI18n()
  const { traceId = '' } = useParams()
  const { search } = useLocation()
  const [params, setParams] = useSearchParams()
  const [collapsed, setCollapsed] = useState<ReadonlySet<string>>(new Set())
  // Null means "the whole trace", which is where the page starts: replay is an
  // opt-in walk through the trace, not a mode it opens in.
  const [cursorNs, setCursorNs] = useState<number | null>(null)

  // A trace never changes once it is stored, so this one is fetched and not
  // polled: re-asking every ten seconds would be a query for an answer that
  // cannot have moved.
  const trace = useResource<Trace>((signal) => getTrace(traceId, signal), [traceId])

  const waterfall = useMemo(() => buildWaterfall(trace.data?.spans ?? []), [trace.data])
  const colors = useMemo(() => serviceColors(waterfall.services), [waterfall.services])
  const rows = useMemo(() => visibleRows(waterfall.rows, collapsed), [waterfall.rows, collapsed])
  const gaps = useMemo(() => completeness(waterfall.rows), [waterfall.rows])
  const links = useMemo(
    () => (trace.data ? traceLinks(trace.data) : { upstream: [], downstream: [], unavailable: false }),
    [trace.data],
  )
  // A ten-thousand-span trace is a page that takes seconds to lay out, so a
  // long one draws only the rows on screen; the page scrolls as if all were
  // there, and a selected span is scrolled to.
  const list = useRef<HTMLUListElement>(null)
  const windowed = rows.length > WINDOW_AT
  const shown = useRowWindow(list, rows.length, windowed)

  const selectedId = params.get('span')
  const selected = useMemo(
    () => waterfall.rows.find((row) => row.span.span_id === selectedId) ?? null,
    [waterfall.rows, selectedId],
  )

  const select = useCallback(
    (spanId: string | null) => {
      setParams(
        (previous) => {
          const next = new URLSearchParams(previous)
          if (spanId) next.set('span', spanId)
          else next.delete('span')
          return next
        },
        { replace: true },
      )
    },
    [setParams],
  )

  // The tab lives in the URL with the span, so a link to a slow trace can
  // open on its call tree (the transaction page's snapshots do).
  const view = params.get('view') === 'callgraph' ? 'callgraph' : 'waterfall'
  const showView = useCallback(
    (next: 'waterfall' | 'callgraph') => {
      setParams(
        (previous) => {
          const updated = new URLSearchParams(previous)
          if (next === 'callgraph') updated.set('view', next)
          else updated.delete('view')
          return updated
        },
        { replace: true },
      )
    },
    [setParams],
  )

  const toggle = useCallback((spanId: string) => {
    setCollapsed((previous) => {
      const next = new Set(previous)
      if (next.has(spanId)) next.delete(spanId)
      else next.add(spanId)
      return next
    })
  }, [])

  // Bring a span chosen from the header — or arrived at by link — into view.
  // Optional call: scrolling is a convenience, and an environment without it
  // must still render the trace.
  useEffect(() => {
    if (!selectedId) return
    const element = document.getElementById(`span-${selectedId}`)
    element?.scrollIntoView?.({ block: 'nearest' })
  }, [selectedId, rows])

  const firstError = waterfall.rows.find((row) => row.hasError)
  // The span the request spent longest waiting on: the first place to look
  // when the question is "why was this slow", which a long bar often is not.
  const hotspot = waterfall.rows.reduce<WaterfallRow | undefined>(
    (worst, row) => (row.criticalNs > (worst?.criticalNs ?? 0) ? row : worst),
    undefined,
  )
  const selectedIndex = selectedId ? rows.findIndex((row) => row.span.span_id === selectedId) : -1
  useScrollToRow(list, selectedIndex, windowed)

  if (trace.loading) {
    return (
      <>
        <PageHeader title={t('trace.title')} />
        <Panel>
          <Spinner label={t('trace.loading')} />
        </Panel>
      </>
    )
  }

  if (trace.error) {
    const missing = trace.error instanceof ApiError && trace.error.status === 404
    return (
      <>
        <PageHeader title={t('trace.title')} meta={<span className="mono">{traceId}</span>} />
        <Panel>
          {missing ? (
            <EmptyState
              title={t('trace.missing.title')}
              hint={t('trace.missing.hint')}
            />
          ) : (
            <ErrorState error={trace.error} onRetry={trace.reload} />
          )}
        </Panel>
      </>
    )
  }

  const summary = trace.data

  return (
    <>
      <PageHeader
        title={
          <>
            {summary?.root_service}
            <span className="page-title-sub">{summary?.root_operation}</span>
          </>
        }
        meta={
          <>
            <span className="mono">{traceId}</span>
            {summary?.environment && <Pill>{summary.environment}</Pill>}
            <span>{formatClock(summary?.start ?? '')}</span>
          </>
        }
        actions={
          <>
            {firstError && (
              <button type="button" className="button" onClick={() => select(firstError.span.span_id)}>
                {t('trace.firstError')}
              </button>
            )}
            {hotspot && (
              <button type="button" className="button" onClick={() => select(hotspot.span.span_id)}>
                {t('trace.hotspot')}
              </button>
            )}
            <Link className="button" to={`/traces/compare?${new URLSearchParams({ a: traceId })}`}>
              {t('trace.compare')}
            </Link>
            <Link
              className="button"
              to={{ pathname: '/traces', search: search || undefined }}
            >
              {t('trace.back')}
            </Link>
          </>
        }
      />

      <div className="stat-row">
        <Stat
          label={t('trace.stat.duration')}
          value={formatDurationNs(summary?.duration_ns ?? 0)}
          hint={t('trace.stat.duration.hint')}
        />
        <Stat
          label={t('trace.stat.spans')}
          value={formatCount(waterfall.rows.length)}
          hint={t('trace.stat.services', { count: waterfall.services.length })}
        />
        <Stat
          label={t('trace.stat.errors')}
          value={formatCount(waterfall.errorCount)}
          hint={
            waterfall.rows.length > 0
              ? t('trace.stat.ofSpans', {
                  share: formatPercent(waterfall.errorCount / waterfall.rows.length),
                })
              : undefined
          }
          tone={waterfall.errorCount > 0 ? 'error' : 'ok'}
        />
        {hotspot && (
          <Stat
            label={t('trace.stat.critical')}
            value={formatDurationNs(hotspot.criticalNs)}
            hint={`${hotspot.span.service} › ${hotspot.span.operation}`}
          />
        )}
        <Stat
          label={t('trace.stat.depth')}
          value={String(waterfall.maxDepth + 1)}
          hint={t('trace.stat.depth.hint')}
        />
      </div>

      <TraceLinks links={links} onSelect={select} />

      <div className="trace-tabs" role="tablist">
        {(['waterfall', 'callgraph'] as const).map((name) => (
          <button
            key={name}
            role="tab"
            type="button"
            aria-selected={view === name}
            className={view === name ? 'trace-tab trace-tab-active' : 'trace-tab'}
            onClick={() => showView(name)}
          >
            {t(name === 'waterfall' ? 'trace.waterfall' : 'callgraph.title')}
          </button>
        ))}
      </div>

      <div className="trace-layout">
        {view === 'callgraph' ? (
          <Panel title={t('callgraph.title')} subtitle={t('callgraph.hint')}>
            <CallGraphView traceId={traceId} selectedId={selectedId} onSelect={select} />
          </Panel>
        ) : (
          <Panel
            title={t('trace.waterfall')}
            subtitle={t('trace.waterfall.hint')}
            flush
          >
            {rows.length === 0 ? (
              <EmptyState
                title={t('trace.empty.title')}
                hint={t('trace.empty.hint')}
              />
            ) : (
              <div className="wf">
                <TraceReplay
                  waterfall={waterfall}
                  {...(params.get('first_bad') ? { firstBadSpanID: params.get('first_bad')! } : {})}
                  {...(params.get('root_cause') ? { rootCauseService: params.get('root_cause')! } : {})}
                  onCursor={setCursorNs}
                  onSelect={select}
                />
                <Ruler durationNs={waterfall.durationNs} />
                {(gaps.orphans > 0 || gaps.skewed > 0) && (
                  <p className="section-hint wf-gaps" role="note">
                    {[
                      gaps.orphans > 0 && tn('trace.gaps.orphans', gaps.orphans),
                      gaps.skewed > 0 && tn('trace.gaps.skewed', gaps.skewed),
                    ]
                      .filter(Boolean)
                      .join(' ')}
                  </p>
                )}
                <ul
                  ref={list}
                  className={windowed ? 'wf-rows wf-rows-windowed' : 'wf-rows'}
                  aria-label={t('trace.rows.label')}
                  style={
                    windowed
                      ? { paddingTop: shown.start * ROW_HEIGHT, paddingBottom: (rows.length - shown.end) * ROW_HEIGHT }
                      : undefined
                  }
                >
                  {rows.slice(shown.start, shown.end).map((row) => (
                    <Row
                      key={row.span.span_id}
                      row={row}
                      color={colors.get(row.span.service) ?? 'var(--idle)'}
                      selected={row.span.span_id === selectedId}
                      cursorNs={cursorNs}
                      collapsed={collapsed.has(row.span.span_id)}
                      onSelect={select}
                      onToggle={toggle}
                    />
                  ))}
                </ul>
              </div>
            )}
          </Panel>
        )}

        <aside className="trace-detail">
          {selected ? (
            <SpanDetail row={selected} search={search} durationNs={waterfall.durationNs} links={links} />
          ) : (
            <div className="trace-detail-empty">
              <p className="trace-detail-title">{t('trace.noSpan.title')}</p>
              <p>
                {t('trace.noSpan.hint')}
                {waterfall.errorCount > 0 && ` ${t('trace.noSpan.errors')}`}
              </p>
            </div>
          )}
        </aside>
      </div>

      <TraceLogs
        traceId={traceId}
        spanId={selectedId}
        {...(summary?.start ? { start: summary.start } : {})}
        {...(summary?.end ? { end: summary.end } : {})}
        services={waterfall.services}
      />
    </>
  )
}

function Ruler({ durationNs }: { durationNs: number }) {
  const ticks = Array.from({ length: RULER_TICKS + 1 }, (_, index) => index / RULER_TICKS)
  return (
    <div className="wf-ruler" aria-hidden="true">
      <div className="wf-ruler-label" />
      <div className="wf-ruler-track">
        {ticks.map((fraction) => (
          <span key={fraction} className="wf-tick" style={{ left: `${fraction * 100}%` }}>
            {formatDurationNs(durationNs * fraction)}
          </span>
        ))}
      </div>
    </div>
  )
}

function Row({
  row,
  color,
  selected,
  collapsed,
  cursorNs,
  onSelect,
  onToggle,
}: {
  row: WaterfallRow
  color: string
  selected: boolean
  collapsed: boolean
  /** Null while replay is not running, which is every row at full strength. */
  cursorNs: number | null
  onSelect: (id: string | null) => void
  onToggle: (id: string) => void
}) {
  const t = useT()
  const { span } = row
  // A span far shorter than the trace still has to be clickable, so the bar
  // has a floor. It is drawn in the same place either way, so the floor
  // changes what can be hit, not where the span appears to start.
  const width = Math.max(row.width * 100, 0.4)
  // The duration sits just past the bar's end, off the colour. A bar that runs
  // into the right edge puts it before the bar instead, and one that spans the
  // whole track (the root, usually) leaves it on the bar, on its own backing.
  const start = row.offset * 100
  const end = start + width
  const placement = end <= 82 ? 'after' : start >= 18 ? 'before' : 'inside'

  return (
    <li
      id={`span-${span.span_id}`}
      className={rowClass(row, selected, cursorNs)}
      style={{ '--depth': row.depth } as React.CSSProperties}
    >
      <div className="wf-label">
        {row.childCount > 0 ? (
          <button
            type="button"
            className="wf-toggle"
            aria-expanded={!collapsed}
            aria-label={t(collapsed ? 'trace.expand' : 'trace.collapse', {
              operation: span.operation,
            })}
            onClick={() => onToggle(span.span_id)}
          >
            <span aria-hidden="true">{collapsed ? '▸' : '▾'}</span>
          </button>
        ) : (
          <span className="wf-toggle wf-toggle-empty" aria-hidden="true" />
        )}

        <button type="button" className="wf-name" onClick={() => onSelect(span.span_id)}>
          <i className="wf-swatch" style={{ background: color }} aria-hidden="true" />
          <span className="wf-service">{span.service}</span>
          <span className="wf-operation">{span.operation}</span>
          {row.orphan && (
            <span className="wf-flag" title={t('trace.detached.hint')}>
              {t('trace.detached')}
            </span>
          )}
          {(span.links?.length ?? 0) > 0 && (
            <span className="wf-flag wf-flag-link" title={t('trace.linked.hint')}>
              {t('trace.linked')}
            </span>
          )}
        </button>
      </div>

      <button
        type="button"
        className="wf-track"
        onClick={() => onSelect(span.span_id)}
        aria-label={t(row.hasError ? 'trace.bar.failed' : 'trace.bar.label', {
          operation: span.operation,
          duration: formatDurationNs(span.duration_ns),
        })}
      >
        <span
          className="wf-bar"
          style={{ left: `${row.offset * 100}%`, width: `${width}%`, background: color }}
        />
        <span
          className={`wf-bar-label wf-bar-label-${placement}`}
          style={{ left: `${placement === 'after' ? end : start}%` }}
        >
          {formatDurationNs(span.duration_ns)}
        </span>
      </button>
    </li>
  )
}

function rowClass(row: WaterfallRow, selected: boolean, cursorNs: number | null): string {
  const classes = ['wf-row']
  if (selected) classes.push('wf-row-selected')
  if (row.hasError) classes.push('wf-row-error')
  if (row.critical) classes.push('wf-row-critical')
  // Dimmed, never removed: the shape of the trace is what an operator orients
  // by, and rows appearing under them as it plays would move everything else.
  if (cursorNs !== null && phaseAt(row, cursorNs) === 'pending') classes.push('wf-row--pending')
  return classes.join(' ')
}

function SpanDetail({
  row,
  search,
  durationNs,
  links,
}: {
  row: WaterfallRow
  search: string
  durationNs: number
  links: Links
}) {
  const t = useT()
  const { span } = row
  const attributes = Object.entries(span.attributes ?? {}).sort(([a], [b]) => a.localeCompare(b))
  const continues = span.links ?? []
  const continuedBy = linkedTo(span.span_id, links.downstream)

  return (
    <>
      <header className="trace-detail-head">
        <h2 className="trace-detail-name">{span.operation}</h2>
        <div className="trace-detail-tags">
          <Link
            className="cell-link"
            to={{ pathname: `/services/${encodeURIComponent(span.service)}`, search }}
          >
            {span.service}
          </Link>
          <Pill>{span.kind}</Pill>
          {span.service_version && <Pill>{span.service_version}</Pill>}
          {row.hasError && (
            // Named for what it was. "Failed" covers a refused connection and
            // a call the caller gave up on, and the fix is in a different
            // service depending on which.
            <span className="trace-detail-error">
              {row.isTimeout ? t('trace.timedOut') : t('trace.failed')}
            </span>
          )}
          {row.attempt > 0 && (
            <Pill>
              {row.attempt === 1 ? t('trace.retry') : t('trace.retryN', { n: row.attempt })}
            </Pill>
          )}
        </div>
        {span.status_message && <p className="trace-detail-message">{span.status_message}</p>}
      </header>

      {span.failure && <FailureSection span={span} failure={span.failure} search={search} />}

      <dl className="trace-detail-grid">
        <Field label={t('trace.stat.duration')} value={formatDurationNs(span.duration_ns)} />
        <Field label={t('trace.field.selfTime')} value={formatDurationNs(row.selfNs)} />
        <Field
          label={t('trace.field.critical')}
          value={row.critical ? formatDurationNs(row.criticalNs) : t('trace.field.critical.off')}
        />
        <Field label={t('trace.field.startsAt')} value={`+${formatDurationNs(row.startNs)}`} />
        <Field
          label={t('trace.field.share')}
          value={durationNs > 0 ? formatPercent(span.duration_ns / durationNs) : '—'}
        />
        <Field label={t('trace.field.fanOut')} value={String(row.childCount)} />
        <Field label={t('trace.field.attempt')} value={String(row.attempt + 1)} />
        <Field label={t('trace.field.span')} value={span.span_id} mono />
      </dl>

      {(span.http_method || span.http_route || span.http_status_code) && (
        <Section title={t('trace.section.http')}>
          <Field label={t('trace.field.method')} value={span.http_method ?? '—'} />
          <Field label={t('trace.field.route')} value={span.http_route ?? '—'} />
          <Field
            label={t('trace.field.status')}
            value={span.http_status_code ? String(span.http_status_code) : '—'}
          />
        </Section>
      )}

      {(span.db_system || span.db_operation || span.db_statement) && (
        <Section title={t('trace.section.database')}>
          <Field label={t('trace.field.system')} value={span.db_system ?? '—'} />
          <Field label={t('column.operation')} value={span.db_operation ?? '—'} />
          {span.db_statement && (
            <div className="trace-statement">
              <dt>{t('trace.field.statement')}</dt>
              <dd>
                <CodeBlock text={span.db_statement} lang="sql" />
              </dd>
            </div>
          )}
        </Section>
      )}

      {span.peer_service && (
        <Section title={t('trace.section.peer')}>
          <Field label={t('common.service')} value={span.peer_service} />
        </Section>
      )}

      {(continues.length > 0 || continuedBy.length > 0) && (
        <Section title={t('trace.section.links')}>
          {continues.map((link) => (
            <div key={`${link.trace_id}/${link.span_id}`} className="trace-field">
              <dt>{t('trace.links.upstream')}</dt>
              <dd className="mono">
                <Link to={linkTarget(link.trace_id, link.span_id)}>{link.trace_id.slice(0, 16)}…</Link>
              </dd>
            </div>
          ))}
          {continuedBy.map((linked) => (
            <div key={`${linked.trace_id}/${linked.span_id}`} className="trace-field">
              <dt>{t('trace.links.downstream')}</dt>
              <dd>
                <Link to={linkTarget(linked.trace_id, linked.span_id)}>
                  {linked.service} › {linked.operation}
                </Link>
              </dd>
            </div>
          ))}
        </Section>
      )}

      {attributes.length > 0 && (
        <Section title={t('trace.section.attributes')}>
          {attributes.map(([key, value]) => (
            <div key={key} className="trace-field">
              <dt>{key}</dt>
              <dd className="mono" title={t('trace.attr.find')}>
                {/* Every other trace with this value: the way from one bad
                    request to "is it all of tenant acme, or just this one". */}
                <Link to={`/traces?${new URLSearchParams({ attr: `${key}=${value}` })}`}>{value}</Link>
              </dd>
            </div>
          ))}
        </Section>
      )}
    </>
  )
}

/*
 * What failed and where, and the way to its cause and fix: the errors page's
 * card for this failure. The span is one request; the card is every request
 * that failed this way, with why it happens and what to do.
 */
function FailureSection({ span, failure, search }: { span: TraceSpan; failure: SpanFailure; search: string }) {
  const t = useT()
  const say = useSay()
  const resolveWindow = useWindowResolver()
  const card = problemHref(
    { service: span.service, ...failure.problem },
    failureSearch(search, span.start, resolveWindow().from, Date.now()),
  )
  return (
    <section className="trace-section trace-failure">
      <h3 className="trace-section-title">{t('trace.section.failure')}</h3>
      {failure.plain && <p className="trace-failure-plain">{say(failure.plain)}</p>}
      {/* A span with no exception and no message: the line its request
          logged, or why there is none, as on the errors page. */}
      <FailureMessage failure={{ log_message: failure.log_message }} className="trace-failure-log" />
      {!failure.log_message && failure.logs && <p className="trace-failure-note">{t(`failure.logs.${failure.logs}`)}</p>}
      <dl className="trace-detail-grid">
        {failure.type && <Field label={t('trace.failure.type')} value={failure.type} mono />}
        <div className="trace-field">
          <dt>{t('problem.line')}</dt>
          <dd className="mono">
            {failure.location ? shownPlace(failure.location, failure.in_library) : t('trace.failure.noLine')}
            {failure.location && failure.in_library && <em className="trace-failure-note"> {t('problem.inLibrary')}</em>}
          </dd>
        </div>
      </dl>
      <Link className="button trace-failure-open" to={card}>
        {t('trace.failure.open')}
      </Link>
    </section>
  )
}

function Section({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <section className="trace-section">
      <h3 className="trace-section-title">{title}</h3>
      <dl className="trace-detail-grid">{children}</dl>
    </section>
  )
}

function Field({ label, value, mono }: { label: string; value: string; mono?: boolean }) {
  return (
    <div className="trace-field">
      <dt>{label}</dt>
      <dd className={mono ? 'mono' : undefined} title={value}>
        {value}
      </dd>
    </div>
  )
}
