import { useCallback, useEffect, useId, useMemo, useRef, useState } from 'react'
import { useSearchParams } from 'react-router'

import { API_BASE, LOG_LEVELS, buildQuery, getLogPatterns, getLogVolume, getLogs } from '../lib/api'
import type { LogLine, LogPatternsResponse, LogVolume, LogsResponse } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useQueryState, useWindowResolver } from '../state/query'
import { TimeSeriesChart } from '../charts/TimeSeriesChart'
import { EmptyState, ErrorState, PageHeader, Panel, Pill, Spinner } from '../ui/primitives'
import { formatClock, formatCount } from '../lib/format'
import { useT } from '../i18n/I18nProvider'
import { SelectField } from '../ui/Field'
import './logs.css'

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
 */

type Tab = 'stream' | 'patterns'

/** How often the tail's own frames are counted as one render. A burst that
 *  arrives in twenty frames should not be twenty React renders. */
const TAIL_CAP = 1000

export function Logs() {
  const t = useT()
  const resolveWindow = useWindowResolver()
  const { range, env, refresh, services } = useQueryState()
  const [params, setParams] = useSearchParams()

  const service = params.get('service') ?? ''
  const level = params.get('level') ?? ''
  const search = params.get('q') ?? ''
  const pattern = params.get('pattern') ?? ''
  const traceId = params.get('trace_id') ?? ''
  const tab = (params.get('tab') as Tab) || 'stream'
  const [live, setLive] = useState(false)
  const [draft, setDraft] = useState(search)
  const searchID = useId()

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
      ...(search ? { q: search } : {}),
      ...(pattern ? { pattern } : {}),
      ...(traceId ? { trace_id: traceId } : {}),
    }),
    [service, level, search, pattern, traceId],
  )

  // Live tail replaces polling rather than adding to it: two sources writing
  // the same list is how a console shows a line twice.
  const pollMs = live ? 0 : refresh.ms

  const logs = useResource<LogsResponse>(
    (signal) => getLogs({ ...resolveWindow(), ...filter, limit: 200 }, signal),
    [range.id, env, filter, tab],
    tab === 'stream' ? pollMs : 0,
  )

  const volume = useResource<LogVolume>(
    (signal) => getLogVolume({ ...resolveWindow(), ...filter }, signal),
    [range.id, env, filter, tab],
    tab === 'stream' ? pollMs : 0,
  )

  const patterns = useResource<LogPatternsResponse>(
    (signal) =>
      getLogPatterns({ ...resolveWindow(), ...(service ? { service } : {}), limit: 100 }, signal),
    [range.id, env, service, tab],
    tab === 'patterns' ? refresh.ms : 0,
  )

  const tailed = useLiveTail(live && tab === 'stream', filter)

  const lines = useMemo(() => {
    const base = logs.data?.lines ?? []
    if (!live || tailed.length === 0) return base
    // The tail carries what arrived after the page loaded; the query carries
    // what was already there. Merging by timestamp and id keeps a line that
    // both of them saw from appearing twice.
    const seen = new Set(base.map(lineKey))
    const merged = [...tailed.filter((line) => !seen.has(lineKey(line))).reverse(), ...base]
    return merged.slice(0, TAIL_CAP)
  }, [logs.data, tailed, live])

  const serviceNames = useMemo(
    () => (services.data?.services ?? []).map((s) => s.name).sort(),
    [services.data],
  )

  const chart = useMemo(() => {
    const points = volume.data?.points ?? []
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
            />
          </form>

          <label className="log-field log-live">
            <input type="checkbox" checked={live} onChange={(e) => setLive(e.target.checked)} />
            <span>{t('logs.liveTail')}</span>
          </label>
        </div>

        {(pattern || traceId) && (
          <div className="log-chips">
            {pattern && (
              <button type="button" className="log-chip" onClick={() => setParam('pattern', '')}>
                {t('logs.chip.pattern', { hash: pattern.slice(0, 8) })} ✕
              </button>
            )}
            {traceId && (
              <button type="button" className="log-chip" onClick={() => setParam('trace_id', '')}>
                {t('logs.chip.trace', { id: traceId.slice(0, 12) })} ✕
              </button>
            )}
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
                series={[
                  {
                    id: 'total',
                    label: t('logs.series.all'),
                    values: chart.total,
                    color: 'var(--plasma-500)',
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

          <Panel
            title={t('logs.tab.stream')}
            actions={
              live ? (
                <Pill title={t('logs.live.title')}>{t('logs.live')}</Pill>
              ) : (
                <span className="log-count">{t('logs.count', { count: lines.length })}</span>
              )
            }
          >
            {logs.error ? (
              <ErrorState error={logs.error} onRetry={logs.reload} />
            ) : logs.loading ? (
              <Spinner label={t('logs.loading')} />
            ) : lines.length === 0 ? (
              <EmptyState
                title={t('logs.empty.title')}
                hint={t('logs.empty.hint')}
              />
            ) : (
              <ol className="log-list">
                {lines.map((line) => (
                  <LogRow
                    key={lineKey(line)}
                    line={line}
                    onPattern={() => setFilters({ pattern: line.pattern_hash, tab: '' })}
                  />
                ))}
              </ol>
            )}
          </Panel>
        </>
      ) : (
        <Panel title={t('logs.tab.patterns')} subtitle={t('logs.patterns.hint')}>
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
                          onClick={() => setFilters({ pattern: row.hash, tab: '' })}
                        >
                          <code className={`log-template log-level-${row.level}`}>{row.template}</code>
                        </button>
                        <p className="log-sample">{row.sample}</p>
                      </td>
                      <td>{row.service}</td>
                      <td className="numeric">{formatCount(row.count)}</td>
                      <td className="numeric">{row.errors > 0 ? formatCount(row.errors) : '—'}</td>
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

function LogRow({ line, onPattern }: { line: LogLine; onPattern: () => void }) {
  const t = useT()
  const [open, setOpen] = useState(false)
  const attributes = Object.entries(line.attributes ?? {})
  // Only worth showing when the two disagree: a clock minutes out of step is
  // the one thing this field is kept for.
  const skewed = line.observed && Math.abs(Date.parse(line.observed) - Date.parse(line.timestamp)) > 60_000

  return (
    <li className={`log-row log-level-${line.level}`}>
      <button type="button" className="log-line" onClick={() => setOpen((v) => !v)}>
        <time className="log-time">{formatClock(line.timestamp)}</time>
        <span className="log-badge">{line.level}</span>
        <span className="log-service">{line.service}</span>
        <span className="log-body">{line.body}</span>
      </button>

      {open && (
        <div className="log-detail">
          <dl>
            {line.trace_id && (
              <>
                <dt>{t('logs.detail.trace')}</dt>
                <dd>
                  <a href={`/traces/${line.trace_id}`}>{line.trace_id}</a>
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
            <dt>{t('logs.detail.scope')}</dt>
            <dd>{line.scope || '—'}</dd>
            {attributes.map(([key, value]) => (
              <div key={key} className="log-attr">
                <dt>{key}</dt>
                <dd>{value}</dd>
              </div>
            ))}
          </dl>
          <button type="button" className="log-pattern-link" onClick={onPattern}>
            {t('logs.showShape')}
          </button>
        </div>
      )}
    </li>
  )
}

/** A line's identity for de-duplication. Two lines from one process in the same
 *  nanosecond with the same body are the same line as far as a reader is
 *  concerned, and treating them otherwise would double every tailed burst. */
function lineKey(line: LogLine): string {
  return `${line.timestamp}|${line.service}|${line.span_id}|${line.body}`
}

/**
 * Live tail over server-sent events.
 *
 * The connection is opened only while the toggle is on, and it is torn down
 * when the filter changes: a tail of the previous question interleaved with the
 * new one is worse than no tail at all.
 */
function useLiveTail(enabled: boolean, filter: Record<string, string>): LogLine[] {
  const [lines, setLines] = useState<LogLine[]>([])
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
      return
    }

    const source = new EventSource(`${API_BASE}/logs/tail${buildQuery(filter)}`)
    source.addEventListener('logs', (event) => {
      try {
        const payload = JSON.parse((event as MessageEvent).data) as { lines: LogLine[] | null }
        const batch = payload.lines ?? []
        if (batch.length === 0) return
        setLines((previous) => [...previous, ...batch].slice(-TAIL_CAP))
      } catch {
        // A frame that does not parse is a frame to skip, not a reason to drop
        // the connection: the next one is two seconds away.
      }
    })

    return () => source.close()
  }, [enabled, key])

  return lines
}
