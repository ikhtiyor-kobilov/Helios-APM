import { useMemo, useState } from 'react'
import { Link, useLocation } from 'react-router'

import { getRequests } from '../lib/api'
import type { RequestSample } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useAppWindowResolver, useQueryState } from '../state/query'
import { useT } from '../i18n/I18nProvider'
import { DataTable } from '../ui/DataTable'
import type { Column } from '../ui/DataTable'
import { EmptyState, ErrorState, Spinner } from '../ui/primitives'
import { formatClock, formatCount, formatDurationNs } from '../lib/format'
import { matchesName } from '../ui/NameSearch'
import { statusClass } from './facets'

/*
 * The requests that took longer than their own operation's normal, slowest
 * first: graded by the API against each operation's baseline (or a static
 * threshold where one is set), so "slow" means slow for that endpoint, not
 * slower than some other one. Each opens its trace, where the time is split
 * span by span.
 */

const GRADES = ['stalled', 'very_slow', 'slow'] as const
type Grade = (typeof GRADES)[number]
const LIMIT = 100

export function SlowRequests({ service, query }: { service: string; query: string }) {
  const t = useT()
  const { search } = useLocation()
  const resolveWindow = useAppWindowResolver()
  const { range, env, app, refresh } = useQueryState()
  const [grade, setGrade] = useState<Grade | ''>('')

  const loaded = useResource(
    async (signal) => {
      const window = resolveWindow()
      const lists = await Promise.all(
        GRADES.map((category) =>
          getRequests(
            {
              ...window,
              category,
              limit: LIMIT,
              ...(service ? { services: service } : {}),
            },
            signal,
          ).then((r) => r.requests ?? []),
        ),
      )
      return Object.fromEntries(GRADES.map((g, i) => [g, lists[i] ?? []])) as Record<Grade, RequestSample[]>
    },
    [range.id, env, app, service],
    refresh.ms,
  )

  const rows = useMemo(() => {
    const data = loaded.data
    if (!data) return []
    const picked = grade ? data[grade] : GRADES.flatMap((g) => data[g])
    return picked.filter((r) => matchesName(query, r.operation, r.service, r.message ?? '')).sort((a, b) => b.duration_ns - a.duration_ns)
  }, [loaded.data, grade, query])

  const columns: Column<RequestSample>[] = [
    {
      key: 'request',
      grow: true,
      header: t('insight.column.request'),
      compare: (a, b) => a.operation.localeCompare(b.operation),
      render: (r) => (
        <span className="tx-row-text">
          <Link className="cell-name" to={{ pathname: `/traces/${r.trace_id}`, search }}>
            <i className={`errx-grade is-${r.category}`} aria-hidden="true" />
            {r.operation}
          </Link>
          <span className="cell-sub">
            {r.service} · {t(`insight.category.${r.category}`).toLowerCase()}
          </span>
        </span>
      ),
    },
    {
      key: 'status',
      header: t('insight.column.status'),
      render: (r) => (
        <span className="errx-status-cell">
          {r.http_status ? (
            <span className={statusClass(r.http_status)}>{r.http_status}</span>
          ) : r.status === 'error' ? (
            <span className="errx-code is-5xx">ERR</span>
          ) : (
            <span className="cell-sub">—</span>
          )}
          {r.message && (
            <span className="cell-sub cell-clamp" title={r.message}>
              {r.message}
            </span>
          )}
        </span>
      ),
    },
    {
      key: 'duration',
      header: t('insight.column.duration'),
      numeric: true,
      align: 'right',
      compare: (a, b) => a.duration_ns - b.duration_ns,
      render: (r) => (
        <span className="tx-row-text errx-right">
          <strong className="num">{formatDurationNs(r.duration_ns)}</strong>
          {r.slow_ns ? <span className="cell-sub">{t('errx.slow.above', { limit: formatDurationNs(r.slow_ns) })}</span> : null}
        </span>
      ),
    },
    {
      key: 'time',
      drop: 1,
      header: t('insight.column.time'),
      numeric: true,
      align: 'right',
      compare: (a, b) => Date.parse(a.ts) - Date.parse(b.ts),
      render: (r) => <span className="num">{formatClock(r.ts)}</span>,
    },
  ]

  if (loaded.loading && !loaded.data) return <Spinner />
  if (loaded.error) return <ErrorState error={loaded.error} onRetry={loaded.reload} />

  const data = loaded.data
  return (
    <>
      <div className="errx-toolbar" role="group" aria-label={t('errx.filter.label')}>
        <Chip
          active={grade === ''}
          onClick={() => setGrade('')}
          label={t('errx.filter.all')}
          count={data ? GRADES.reduce((n, g) => n + data[g].length, 0) : 0}
          capped={GRADES.some((g) => (data?.[g].length ?? 0) >= LIMIT)}
        />
        {GRADES.map((g) => (
          <Chip
            key={g}
            active={grade === g}
            onClick={() => setGrade(g)}
            label={t(`insight.category.${g}`)}
            count={data?.[g].length ?? 0}
            capped={(data?.[g].length ?? 0) >= LIMIT}
          />
        ))}
      </div>
      {rows.length === 0 ? (
        <EmptyState title={t('errx.slow.none')} hint={t('errx.slow.none.hint')} />
      ) : (
        <DataTable
          caption={t('errx.tab.slow')}
          columns={columns}
          rows={rows}
          rowKey={(r) => `${r.trace_id}|${r.ts}|${r.service}`}
          initialSort={{ key: 'duration', direction: 'desc' }}
          pageSize={25}
        />
      )}
    </>
  )
}

export function Chip({ active, onClick, label, count, capped }: { active: boolean; onClick: () => void; label: string; count?: number; capped?: boolean }) {
  return (
    <button type="button" className={active ? 'errx-chip is-active' : 'errx-chip'} aria-pressed={active} onClick={onClick}>
      {label}
      {count !== undefined && (
        <span className="errx-chip-count num">
          {formatCount(count)}
          {capped ? '+' : ''}
        </span>
      )}
    </button>
  )
}
