import { useCallback, useEffect, useId, useMemo, useRef, useState } from 'react'
import { Link, useSearchParams } from 'react-router'

import { API_BASE, LOG_LEVELS, buildQuery, getLogPatterns, getLogVolume, getLogs } from '../lib/api'
import { fillLogVolume } from '../charts/buckets'
import type { LogLine, LogPatternsResponse, LogVolume, LogsResponse } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { tailRate, tailView } from '../logs/tail'
import { useAppWindowResolver, useQueryState } from '../state/query'
import { TimeSeriesChart } from '../charts/TimeSeriesChart'
import { SavedSearches } from '../shell/SavedSearches'
import { EmptyState, ErrorState, PageHeader, Panel, Pill, Spinner } from '../ui/primitives'
import { formatClock, formatCount } from '../lib/format'
import { useT } from '../i18n/I18nProvider'
import { SelectField } from '../ui/Field'
import { LogRootCause } from '../logs/LogRootCause'
import {
  download,
  highlight,
  lineKey,
  linesAsJSON,
  linesAsText,
  rootCauseCandidate,
  toggleSelection,
} from '../logs/selection'
import './logs.css'
import { copyText } from '../lib/clipboard'
import { WidenRange } from '../ui/WidenRange'

/*
 * The log stream.
 *
 * Two views of one window, and the filter is shared between them: patterns
 * answer "what is this service saying", the stream answers "show me those
 * lines". Clicking a pattern is what connects them, which is why the pattern
 * hash lives in the URL like every other filter — the useful artefact of a
 * search during an incident is the link to it.
 *
 * The histogram is above the stream rather than beside it because the shape of
 * an error spike against a flat info line is the question the page is opened
 * with; the lines are the follow-up.
 *
 * Lines can be picked — one at a time, or a run of them with shift — and
 * what is picked can be copied, downloaded, or asked "why": the root cause
 * panel follows the line into its trace, its stack, its history and the
 * changes before it.
 */

type Tab = 'stream' | 'patterns'

/** How many lines the stream holds at most, tail included. */
const TAIL_CAP = 1000

/** One page of the stream. */
const PAGE = 200

export function Logs() {
  const t = useT()
  const resolveWindow = useAppWindowResolver()
  const { range, env, app, refresh, services } = useQueryState()
  const [params, setParams] = useSearchParams()

  const service = params.get('service') ?? ''
  const level = params.get('level') ?? ''
  const search = params.get('q') ?? ''
  const pattern = params.get('pattern') ?? ''
  const traceId = params.get('trace_id') ?? ''
  // `key=value`, one at a time, the same shape the request lists filter on.
  const attr = params.get('attr') ?? ''
  const onlyNew = params.get('new') === 'true'
  const tab = (params.get('tab') as Tab) || 'stream'
  const [live, setLive] = useState(false)
  const [draft, setDraft] = useState(search)
  const searchID = useId()

  const [selected, setSelected] = useState<Set<string>>(() => new Set())
  const [anchor, setAnchor] = useState<number | null>(null)
  const [wrap, setWrap] = useState(true)
  const [rootCause, setRootCause] = useState<LogLine | null>(null)
  const [older, setOlder] = useState<LogLine[]>([])
  const [olderState, setOlderState] = useState<'idle' | 'loading' | 'done'>('idle')
  const [notice, setNotice] = useState<string | null>(null)
  const rootCauseRef = useRef<HTMLDivElement>(null)

  useEffect(() => setDraft(search), [search])

  // Several keys at once, and never one call per key: react-router hands the
  // updater the URL as it is now, so two calls in one handler both start from
  // the pre-click state and the second silently discards the first.
  const setFilters = useCallback(
    (updates: Record<string, string>) => {
      setParams(
        (previous) => {
          const next = new URLSearchParams(previous)
          for (const [key, value] of Object.entries(updates)) {
            if (value) next.set(key, value)
            else next.delete(key)
          }
          return next
        },
        { replace: true },
      )
    },
    [setParams],
  )

  const setParam = useCallback(
    (key: string, value: string) => setFilters({ [key]: value }),
    [setFilters],
  )

  const filter = useMemo(
    () => ({
      ...(service ? { service } : {}),
      ...(level ? { level } : {}),
      // The box is a search language (service:, level:, @attr:, -word); the
      // API parses it, so the stream, the histogram and live tail agree.
      ...(search ? { query: search } : {}),
      ...(pattern ? { pattern } : {}),
      ...(traceId ? { trace_id: traceId } : {}),
      ...(attr ? { attr } : {}),
    }),
    [service, level, search, pattern, traceId, attr],
  )

  // Live tail replaces polling rather than adding to it: two sources writing
  // the same list is how a console shows a line twice.
  const pollMs = live ? 0 : refresh.ms

  const logs = useResource<LogsResponse>(
    (signal) => getLogs({ ...resolveWindow(), ...filter, limit: PAGE }, signal),
    [range.id, env, app, filter, tab],
    tab === 'stream' ? pollMs : 0,
  )

  const volume = useResource<LogVolume>(
    (signal) => getLogVolume({ ...resolveWindow(), ...filter }, signal),
    [range.id, env, app, filter, tab],
    tab === 'stream' ? pollMs : 0,
  )

  const patterns = useResource<LogPatternsResponse>(
    (signal) =>
      getLogPatterns(
        { ...resolveWindow(), ...(service ? { service } : {}), ...(onlyNew ? { new: 'true' as const } : {}), limit: 100 },
        signal,
      ),
    [range.id, env, app, service, onlyNew, tab],
    tab === 'patterns' ? refresh.ms : 0,
  )

  // The tail is a list of the application's like the page it streams into.
  const tailFilter = useMemo(() => ({ ...filter, ...(app ? { app } : {}), ...(env ? { env } : {}) }), [filter, app, env])
  const tail = useLiveTail(live && tab === 'stream', tailFilter)
  // The tail as it was when paused; null while it runs. Turning the tail off
  // forgets it, so turning it on again starts running.
  const [frozen, setFrozen] = useState<LogLine[] | null>(null)
  useEffect(() => {
    if (!live) setFrozen(null)
  }, [live])
  // Selecting lines is reading them: the stream holds still until resumed,
  // or the selected lines would slide away under the pointer.
  useEffect(() => {
    if (live && selected.size > 0 && frozen === null) setFrozen(tail.lines)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [live, selected.size])
  const { shown: tailed, waiting } = tailView(tail.lines, frozen)
  const rate = tailRate(tail.arrivals, Date.now())

  const lines = useMemo(() => {
    const base = [...(logs.data?.lines ?? []), ...older]
    if (!live || tailed.length === 0) return base
    // The tail carries what arrived after the page loaded; the query carries
    // what was already there. Merging by timestamp and id keeps a line that
    // both of them saw from appearing twice.
    const seen = new Set(base.map(lineKey))
    const merged = [...tailed.filter((line) => !seen.has(lineKey(line))).reverse(), ...base]
    return merged.slice(0, TAIL_CAP)
  }, [logs.data, older, tailed, live])

  const keys = useMemo(() => lines.map(lineKey), [lines])
  const chosen = useMemo(() => lines.filter((line) => selected.has(lineKey(line))), [lines, selected])

  // A new question starts a new selection and forgets the older pages that
  // were loaded for the previous one.
  const question = `${JSON.stringify(filter)}|${range.id}|${env}`
  useEffect(() => {
    setSelected(new Set())
    setAnchor(null)
    setOlder([])
    setOlderState('idle')
  }, [question])

  useEffect(() => {
    if (rootCause) rootCauseRef.current?.scrollIntoView?.({ behavior: 'smooth', block: 'start' })
  }, [rootCause])

  useEffect(() => {
    if (!notice) return
    const timer = setTimeout(() => setNotice(null), 2500)
    return () => clearTimeout(timer)
  }, [notice])

  const select = (index: number, rangeClick: boolean) => {
    setSelected((previous) => toggleSelection(previous, keys, index, rangeClick, anchor))
    if (!rangeClick) setAnchor(index)
  }

  const loadOlder = async () => {
    const oldest = lines[lines.length - 1]
    if (!oldest) return
    setOlderState('loading')
    try {
      const page = await getLogs({ ...resolveWindow(), ...filter, before: oldest.timestamp, limit: PAGE })
      const more = page.lines ?? []
      setOlder((previous) => [...previous, ...more])
      setOlderState(more.length < PAGE ? 'done' : 'idle')
    } catch {
      setOlderState('idle')
      setNotice(t('logs.older.failed'))
    }
  }

  const copySelection = async (format: 'text' | 'json') => {
    const ok = await copyText(format === 'json' ? linesAsJSON(chosen) : linesAsText(chosen))
    setNotice(ok ? t('logs.copied', { count: chosen.length }) : t('logs.copy.failed'))
  }

  const exportLines = (format: 'text' | 'json') => {
    const rows = chosen.length > 0 ? chosen : lines
    const stamp = new Date().toISOString().replace(/[:.]/g, '-')
    if (format === 'json') download(`sirius-logs-${stamp}.json`, linesAsJSON(rows), 'application/json')
    else download(`sirius-logs-${stamp}.log`, linesAsText(rows), 'text/plain')
  }

  const serviceNames = useMemo(
    () => (services.data?.services ?? []).map((s) => s.name).sort(),
    [services.data],
  )

  const chart = useMemo(() => {
    const points = volume.data ? fillLogVolume(volume.data) : []
    return {
      timestamps: points.map((p) => p.timestamp),
      total: points.map((p) => p.total),
      warnings: points.map((p) => p.warnings),
      errors: points.map((p) => p.errors),
    }
  }, [volume.data])

  return (
    <div className="page">
      <PageHeader
        title={t('logs.title')}
        meta={t('logs.meta')}
        actions={<SavedSearches path="/logs" />}
      />

      <Panel>
        <div className="log-filters">
          <SelectField
            layout="stacked"
            className="log-field"
            label={t('common.service')}
            value={service}
            onChange={(value) => setParam('service', value)}
            options={[
              { value: '', label: t('logs.services.all') },
              ...serviceNames.map((name) => ({ value: name, label: name })),
            ]}
          />

          <SelectField
            layout="stacked"
            className="log-field"
            label={t('logs.level')}
            value={level}
            onChange={(value) => setParam('level', value)}
            options={[
              { value: '', label: t('logs.level.any') },
              ...LOG_LEVELS.map((name) => ({
                value: name,
                label: t('logs.level.andAbove', { level: name }),
              })),
            ]}
          />

          <form
            className="log-field log-search"
            onSubmit={(e) => {
              e.preventDefault()
              setParam('q', draft.trim())
            }}
          >
            {/* A real label with an htmlFor, not the bare <span> the other
                two fields can get away with: those wrap their control in the
                <label> itself, and this one cannot — it is wrapped in a
                <form> so that Enter submits. It looked identical in the row
                and was the only filter with no accessible name. */}
            <label htmlFor={searchID}>{t('logs.contains')}</label>
            <input
              id={searchID}
              type="search"
              value={draft}
              placeholder={t('logs.contains.placeholder')}
              onChange={(e) => setDraft(e.target.value)}
              aria-describedby={`${searchID}-syntax`}
            />
            <span id={`${searchID}-syntax`} className="log-syntax">
              {t('logs.syntax')}
            </span>
          </form>

          <label className="log-field log-live">
            <input type="checkbox" checked={live} onChange={(e) => setLive(e.target.checked)} />
            <span>{t('logs.liveTail')}</span>
          </label>

          {/* The one filter asked for more than any other during an incident,
              one click away instead of two. */}
          <button
            type="button"
            className="button log-errors-only"
            aria-pressed={level === 'error'}
            onClick={() => setParam('level', level === 'error' ? '' : 'error')}
          >
            {t('logs.errorsOnly')}
          </button>
        </div>

        {(pattern || traceId || service || search || attr) && (
          <div className="log-chips">
            {service && <LogChip label={service} onClear={() => setParam('service', '')} />}
            {search && <LogChip label={`“${search}”`} onClear={() => setParam('q', '')} />}
            {pattern && (
              <LogChip label={t('logs.chip.pattern', { hash: pattern.slice(0, 8) })} onClear={() => setParam('pattern', '')} />
            )}
            {traceId && (
              <LogChip label={t('logs.chip.trace', { id: traceId.slice(0, 12) })} onClear={() => setParam('trace_id', '')} />
            )}
            {attr && <LogChip label={attr.replace('=', ' = ')} onClear={() => setParam('attr', '')} />}
          </div>
        )}
      </Panel>

      <div className="log-tabs" role="tablist">
        {(['stream', 'patterns'] as Tab[]).map((name) => (
          <button
            key={name}
            role="tab"
            type="button"
            aria-selected={tab === name}
            className={tab === name ? 'log-tab log-tab-active' : 'log-tab'}
            onClick={() => setParam('tab', name === 'stream' ? '' : name)}
          >
            {name === 'stream' ? t('logs.tab.stream') : t('logs.tab.patterns')}
          </button>
        ))}
      </div>

      {tab === 'stream' ? (
        <>
          <Panel title={t('logs.volume')}>
            {volume.error ? (
              <ErrorState error={volume.error} onRetry={volume.reload} />
            ) : volume.loading ? (
              <Spinner label={t('logs.volume.loading')} />
            ) : chart.timestamps.length === 0 ? (
              <EmptyState title={t('logs.volume.empty')} />
            ) : (
              <TimeSeriesChart
                label={t('logs.volume.chart')}
                timestamps={chart.timestamps}
                format={(v) => formatCount(v)}
                legend="total"
                series={[
                  {
                    id: 'total',
                    label: t('logs.series.all'),
                    values: chart.total,
                    color: 'var(--secondary-500)',
                    kind: 'area',
                  },
                  {
                    id: 'warnings',
                    label: t('logs.series.warnings'),
                    values: chart.warnings,
                    color: 'var(--warn)',
                  },
                  {
                    id: 'errors',
                    label: t('logs.series.errors'),
                    values: chart.errors,
                    color: 'var(--error)',
                  },
                ]}
              />
            )}
          </Panel>

          {rootCause && (
            <div ref={rootCauseRef} className="log-rc-wrap">
              <Panel>
                <LogRootCause line={rootCause} onClose={() => setRootCause(null)} />
              </Panel>
            </div>
          )}

          <Panel
            title={t('logs.tab.stream')}
            actions={
              live ? (
                <span className="log-live-controls">
                  <Pill title={t('logs.live.title')}>{frozen ? t('logs.live.paused') : t('logs.live')}</Pill>
                  <span className="log-rate num" title={t('logs.live.rate.hint')}>
                    {t('logs.live.rate', { rate: rate < 10 ? rate.toFixed(1) : Math.round(rate) })}
                  </span>
                  <button
                    type="button"
                    className={frozen ? 'button button-primary' : 'button'}
                    aria-pressed={frozen !== null}
                    onClick={() => setFrozen(frozen ? null : tail.lines)}
                  >
                    {frozen ? (waiting > 0 ? t('logs.live.resumeWaiting', { count: waiting }) : t('logs.live.resume')) : t('logs.live.pause')}
                  </button>
                </span>
              ) : (
                <span className="log-count">{t('logs.count', { count: lines.length })}</span>
              )
            }
          >
            {lines.length > 0 && (
              <div className="log-toolbar" role="toolbar" aria-label={t('logs.toolbar')}>
                <label className="log-select-all">
                  <input
                    type="checkbox"
                    checked={chosen.length > 0 && chosen.length === lines.length}
                    ref={(el) => {
                      if (el) el.indeterminate = chosen.length > 0 && chosen.length < lines.length
                    }}
                    onChange={(e) => setSelected(e.target.checked ? new Set(keys) : new Set())}
                  />
                  <span>
                    {chosen.length > 0 ? t('logs.selected', { count: chosen.length }) : t('logs.selectAll')}
                  </span>
                </label>
                {chosen.length > 0 && (
                  <>
                    <button
                      type="button"
                      className="button button-primary"
                      onClick={() => setRootCause(rootCauseCandidate(chosen))}
                      title={t('logs.rc.action.hint')}
                    >
                      {t('logs.rc.action')}
                    </button>
                    <button type="button" className="button" onClick={() => void copySelection('text')}>
                      {t('logs.copy')}
                    </button>
                    <button type="button" className="button" onClick={() => void copySelection('json')}>
                      {t('logs.copyJson')}
                    </button>
                    <button type="button" className="button" onClick={() => setSelected(new Set())}>
                      {t('logs.clearSelection')}
                    </button>
                  </>
                )}
                <span className="log-toolbar-spacer" />
                <button type="button" className="button" onClick={() => exportLines('text')}>
                  {chosen.length > 0 ? t('logs.download.selected') : t('logs.download.all')}
                </button>
                <button type="button" className="button" onClick={() => exportLines('json')}>
                  JSON
                </button>
                <button
                  type="button"
                  className="button"
                  aria-pressed={wrap}
                  onClick={() => setWrap((v) => !v)}
                  title={t('logs.wrap.hint')}
                >
                  {t('logs.wrap')}
                </button>
                {notice && (
                  <span className="log-notice" role="status">
                    {notice}
                  </span>
                )}
              </div>
            )}

            {logs.error ? (
              <ErrorState error={logs.error} onRetry={logs.reload} />
            ) : logs.loading ? (
              <Spinner label={t('logs.loading')} />
            ) : lines.length === 0 ? (
              <EmptyState
                title={t('logs.empty.title')}
                hint={t('logs.empty.hint')} action={<WidenRange />}
              />
            ) : (
              <>
                <ol className={wrap ? 'log-list' : 'log-list log-list-nowrap'}>
                  {lines.map((line, index) => (
                    <LogRow
                      key={keys[index]}
                      line={line}
                      search={search}
                      selected={selected.has(keys[index]!)}
                      onSelect={(rangeClick) => select(index, rangeClick)}
                      onPattern={() => setFilters({ pattern: line.pattern_hash, tab: '' })}
                      onFilter={setFilters}
                      onRootCause={() => setRootCause(line)}
                      onNotice={setNotice}
                    />
                  ))}
                </ol>
                {!live && olderState !== 'done' && lines.length >= PAGE && (
                  <div className="log-more">
                    <button
                      type="button"
                      className="button"
                      disabled={olderState === 'loading'}
                      onClick={() => void loadOlder()}
                    >
                      {olderState === 'loading' ? t('logs.older.loading') : t('logs.older')}
                    </button>
                  </div>
                )}
              </>
            )}
          </Panel>
        </>
      ) : (
        <Panel
          title={t('logs.tab.patterns')}
          subtitle={t('logs.patterns.hint')}
          actions={
            // A shape the service had never written before is the change a
            // busiest-first list buries under the lines it always writes.
            <button
              type="button"
              className="button"
              aria-pressed={onlyNew}
              title={t('logs.patterns.onlyNew.hint')}
              onClick={() => setParam('new', onlyNew ? '' : 'true')}
            >
              {t('logs.patterns.onlyNew')}
            </button>
          }
        >
          {patterns.error ? (
            <ErrorState error={patterns.error} onRetry={patterns.reload} />
          ) : patterns.loading ? (
            <Spinner label={t('logs.patterns.loading')} />
          ) : (patterns.data?.patterns ?? []).length === 0 ? (
            <EmptyState
              title={t('logs.patterns.empty.title')}
              hint={t('logs.patterns.empty.hint')}
            />
          ) : (
            <div className="table-scroll">
              <table className="log-patterns">
                <thead>
                  <tr>
                    <th scope="col">{t('logs.column.pattern')}</th>
                    <th scope="col">{t('common.service')}</th>
                    <th scope="col" className="numeric">
                      {t('logs.column.lines')}
                    </th>
                    <th scope="col" className="numeric">
                      {t('logs.series.errors')}
                    </th>
                    <th scope="col">{t('logs.column.firstSeen')}</th>
                    <th scope="col">{t('logs.column.lastSeen')}</th>
                  </tr>
                </thead>
                <tbody>
                  {(patterns.data?.patterns ?? []).map((row) => (
                    <tr key={`${row.service}:${row.hash}`}>
                      <td>
                        <button
                          type="button"
                          className="log-pattern-open"
                          onClick={() => setFilters({ pattern: row.hash, service: row.service, tab: '' })}
                        >
                          <code className={`log-template log-level-${row.level}`}>{row.template}</code>
                        </button>
                        <p className="log-sample">{row.sample}</p>
                      </td>
                      <td>{row.service}</td>
                      <td className="numeric">{formatCount(row.count)}</td>
                      <td className="numeric">{row.errors > 0 ? formatCount(row.errors) : '—'}</td>
                      <td>{formatClock(row.first_seen)}</td>
                      <td>{formatClock(row.last_seen)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </Panel>
      )}
    </div>
  )
}

interface RowProps {
  line: LogLine
  search: string
  selected: boolean
  onSelect: (range: boolean) => void
  onPattern: () => void
  onFilter: (updates: Record<string, string>) => void
  onRootCause: () => void
  onNotice: (message: string) => void
}

function LogRow({ line, search, selected, onSelect, onPattern, onFilter, onRootCause, onNotice }: RowProps) {
  const t = useT()
  const [open, setOpen] = useState(false)
  const [context, setContext] = useState(false)
  const attributes = Object.entries(line.attributes ?? {})
  // Only worth showing when the two disagree: a clock minutes out of step is
  // the one thing this field is kept for.
  const skewed = line.observed && Math.abs(Date.parse(line.observed) - Date.parse(line.timestamp)) > 60_000
  const failing = line.severity >= 17

  const copy = async (text: string) => {
    onNotice((await copyText(text)) ? t('logs.copied', { count: 1 }) : t('logs.copy.failed'))
  }

  return (
    <li className={`log-row log-level-${line.level}${selected ? ' log-row-selected' : ''}`}>
      <div className="log-row-main">
        <input
          type="checkbox"
          className="log-check"
          aria-label={t('logs.select')}
          checked={selected}
          readOnly
          onClick={(e) => onSelect(e.shiftKey)}
        />
        <button type="button" className="log-line" aria-expanded={open} onClick={() => setOpen((v) => !v)}>
          <time className="log-time" title={line.timestamp}>
            {formatClock(line.timestamp)}
          </time>
          <span className="log-badge">{line.level}</span>
          <span className="log-service">{line.service}</span>
          <span className="log-body">
            {search
              ? highlight(line.body, search).map((part, i) =>
                  part.hit ? <mark key={i}>{part.text}</mark> : <span key={i}>{part.text}</span>,
                )
              : line.body}
          </span>
        </button>
        {failing && (
          <button
            type="button"
            className="log-rc-quick"
            title={t('logs.rc.action.hint')}
            aria-label={t('logs.rc.quick.label')}
            onClick={onRootCause}
          >
            {t('logs.rc.quick')}
          </button>
        )}
      </div>

      {open && (
        <div className="log-detail">
          <div className="log-actions">
            <button type="button" className="button button-primary" onClick={onRootCause}>
              {t('logs.rc.action')}
            </button>
            <button type="button" className="button" aria-pressed={context} onClick={() => setContext((v) => !v)}>
              {t('logs.context')}
            </button>
            <button type="button" className="button" onClick={() => void copy(line.body)}>
              {t('logs.copyLine')}
            </button>
            <button type="button" className="button" onClick={() => void copy(JSON.stringify(line, null, 2))}>
              {t('logs.copyJson')}
            </button>
            <button type="button" className="button" onClick={() => onFilter({ service: line.service })}>
              {t('logs.onlyService', { service: line.service })}
            </button>
            {line.trace_id && (
              <button type="button" className="button" onClick={() => onFilter({ trace_id: line.trace_id })}>
                {t('logs.onlyTrace')}
              </button>
            )}
            <button type="button" className="button" onClick={onPattern}>
              {t('logs.showShape')}
            </button>
          </div>

          {context && <LogContext line={line} />}

          <dl>
            {line.trace_id && (
              <>
                <dt>{t('logs.detail.trace')}</dt>
                <dd>
                  <Link to={`/traces/${line.trace_id}`}>{line.trace_id}</Link>
                </dd>
              </>
            )}
            {line.span_id && (
              <>
                <dt>{t('logs.detail.span')}</dt>
                <dd>
                  <code>{line.span_id}</code>
                </dd>
              </>
            )}
            {skewed && (
              <>
                <dt>{t('logs.detail.observed')}</dt>
                <dd title={t('logs.detail.observed.hint')}>
                  {formatClock(line.observed)}
                </dd>
              </>
            )}
            <dt>{t('logs.detail.time')}</dt>
            <dd>
              <code>{line.timestamp}</code>
            </dd>
            {line.environment && (
              <>
                <dt>{t('logs.detail.environment')}</dt>
                <dd>{line.environment}</dd>
              </>
            )}
            <dt>{t('logs.detail.scope')}</dt>
            <dd>{line.scope || '—'}</dd>
            {attributes.map(([key, value]) => (
              <div key={key} className="log-attr">
                <dt>{key}</dt>
                <dd>
                  <button
                    type="button"
                    className="log-attr-value"
                    title={t('logs.attr.filter')}
                    onClick={() => onFilter({ attr: `${key}=${value}` })}
                  >
                    {value}
                  </button>
                  <button
                    type="button"
                    className="log-attr-copy"
                    aria-label={t('logs.attr.copy')}
                    title={t('logs.attr.copy')}
                    onClick={() => void copy(value)}
                  >
                    ⧉
                  </button>
                </dd>
              </div>
            ))}
          </dl>
        </div>
      )}
    </li>
  )
}

/** The lines the same service wrote around this one, so a line is read with
 *  what came just before it rather than on its own. */
function LogContext({ line }: { line: LogLine }) {
  const t = useT()
  const at = Date.parse(line.timestamp)
  const around = useResource<LogsResponse>(
    (signal) =>
      getLogs(
        {
          service: line.service,
          from: new Date(at - 30_000).toISOString(),
          to: new Date(at + 30_000).toISOString(),
          limit: 80,
        },
        signal,
      ),
    [lineKey(line)],
  )
  if (around.error) return <ErrorState error={around.error} onRetry={around.reload} />
  if (around.loading) return <Spinner label={t('logs.context.loading')} />
  const rows = [...(around.data?.lines ?? [])].sort((a, b) => Date.parse(a.timestamp) - Date.parse(b.timestamp))
  const me = lineKey(line)
  return (
    <ol className="log-context" aria-label={t('logs.context')}>
      {rows.map((row) => {
        const key = lineKey(row)
        return (
          <li key={key} className={`log-context-row log-level-${row.level}${key === me ? ' log-context-me' : ''}`}>
            <time className="log-time">{formatClock(row.timestamp)}</time>
            <span className="log-badge">{row.level}</span>
            <span className="log-body">{row.body}</span>
          </li>
        )
      })}
    </ol>
  )
}

/**
 * Live tail over server-sent events.
 *
 * The connection is opened only while the toggle is on, and it is torn down
 * when the filter changes: a tail of the previous question interleaved with the
 * new one is worse than no tail at all.
 */
function useLiveTail(enabled: boolean, filter: Record<string, string>): { lines: LogLine[]; arrivals: { at: number; count: number }[] } {
  const [lines, setLines] = useState<LogLine[]>([])
  // When each batch came and how big it was: the lines-a-second beside the
  // pause button. Only the last minute is kept.
  const [arrivals, setArrivals] = useState<{ at: number; count: number }[]>([])
  const key = JSON.stringify(filter)
  const keyRef = useRef(key)

  useEffect(() => {
    if (keyRef.current !== key) {
      keyRef.current = key
      setLines([])
    }
  }, [key])

  useEffect(() => {
    if (!enabled || typeof EventSource === 'undefined') {
      setLines([])
      setArrivals([])
      return
    }

    const source = new EventSource(`${API_BASE}/logs/tail${buildQuery(filter)}`)
    source.addEventListener('logs', (event) => {
      try {
        const payload = JSON.parse((event as MessageEvent).data) as { lines: LogLine[] | null }
        const batch = payload.lines ?? []
        if (batch.length === 0) return
        setLines((previous) => [...previous, ...batch].slice(-TAIL_CAP))
        const at = Date.now()
        setArrivals((previous) => [...previous.filter((arrival) => at - arrival.at < 60_000), { at, count: batch.length }])
      } catch {
        // A frame that does not parse is a frame to skip, not a reason to drop
        // the connection: the next one is two seconds away.
      }
    })

    return () => source.close()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [enabled, key])

  return { lines, arrivals }
}

/* The ✕ is a picture of "remove", not a word: a screen reader would read it as
   "multiplication x", so the button is named for what pressing it does. */
function LogChip({ label, onClear }: { label: string; onClear: () => void }) {
  const t = useT()
  return (
    <button type="button" className="log-chip" onClick={onClear} aria-label={t('logs.chip.remove', { label })}>
      {label} <span aria-hidden="true">✕</span>
    </button>
  )
}
