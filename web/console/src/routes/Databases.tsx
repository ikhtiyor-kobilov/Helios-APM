import { useMemo, useState } from 'react'
import { Link, useLocation } from 'react-router'
import { NameSearch, matchesName, useNameQuery } from '../ui/NameSearch'

import { getDatabases } from '../lib/api'
import type { Database, DatabaseStatement, StatementVerdict } from '../lib/api'
import { GRADE_VAR } from '../insight/grades'
import { CopyButton } from '../ui/CopyButton'
import { useResource } from '../hooks/useResource'
import { useAppWindowResolver, useQueryState } from '../state/query'
import { useT } from '../i18n/I18nProvider'
import { DataTable } from '../ui/DataTable'
import type { Column } from '../ui/DataTable'
import { EmptyState, ErrorState, PageHeader, Panel, Spinner, Stat, StatusDot } from '../ui/primitives'
import { formatCount, formatDurationNs, formatPercent, formatRate, formatDecimal } from '../lib/format'
import { HEALTH_VAR, healthOf } from '../lib/health'
import { BackendsSection } from './BackendsSection'
import { backendHref } from '../transactions/status'
import { Sections } from '../ui/Sections'
import '../transactions/transactions.css'
import './routes.css'
import { Highlighted } from '../ui/CodeBlock'

/*
 * Databases: where the estate's database time goes, statement by statement.
 *
 * "The database is slow" is the most expensive sentence in operations because
 * nobody can put a number on it. This page puts three: which statement the
 * time goes to, how many times one request makes it, and what changed against
 * the window before. Forty calls to the same SELECT per request is a loop in
 * somebody's code, whatever the database is doing, and it is the first thing
 * an APM's database view is opened to find.
 *
 * The verdicts are the investigation's own — a statement this page calls
 * amplified is the statement an incident's root cause names.
 */

const GRADED = ['stalled', 'very_slow', 'slow'] as const

const VERDICTS: StatementVerdict[] = ['amplified', 'repeated', 'slower', 'failing', 'new']

/** Ten calls per request is where a repeated statement stops being a design
 *  and starts being a loop. */
const LOOP_CALLS = 10

export function Databases() {
  const t = useT()
  const { search } = useLocation()
  const [query] = useNameQuery()
  const resolveWindow = useAppWindowResolver()
  const { range, env, app, refresh } = useQueryState()
  const [verdict, setVerdict] = useState<StatementVerdict | ''>('')

  const loaded = useResource((signal) => getDatabases(resolveWindow(), signal), [range.id, env, app], refresh.ms)
  const databases = loaded.data?.databases ?? []
  const statements = loaded.data?.statements ?? []

  const counts = useMemo(() => {
    const out: Record<StatementVerdict, number> = { amplified: 0, repeated: 0, slower: 0, failing: 0, new: 0 }
    for (const statement of statements) for (const v of statement.verdicts ?? []) out[v] += 1
    return out
  }, [statements])
  const totals = useMemo(() => {
    let time = 0
    let calls = 0
    let errors = 0
    let rate = 0
    for (const db of databases) {
      time += db.total_ns
      calls += db.calls
      errors += db.errors
      rate += db.calls_per_sec
    }
    return { time, calls, errors, rate }
  }, [databases])
  const loops = statements.filter((statement) => statement.calls_per_request >= LOOP_CALLS).length

  const shown = verdict ? statements.filter((statement) => statement.verdicts?.includes(verdict)) : statements

  return (
    <>
      <PageHeader
        title={t('dbs.title')}
        meta={
          <>
            <span>{range.label.toLowerCase()}</span>
            <span>{t('dbs.vsBefore')}</span>
          </>
        }
      />

      {loaded.loading && !loaded.data ? (
        <Panel>
          <Spinner label={t('dbs.loading')} />
        </Panel>
      ) : loaded.error ? (
        <Panel>
          <ErrorState error={loaded.error} onRetry={loaded.reload} />
        </Panel>
      ) : databases.length === 0 && statements.length === 0 ? (
        <>
          <Panel>
            <EmptyState title={t('dbs.none')} hint={t('dbs.none.hint')} />
          </Panel>
          {/* No database is no reason to hide the caches and brokers. */}
          <BackendsSection />
        </>
      ) : (
        <>
          <div className="stat-row">
            <Stat label={t('dbs.databases')} value={formatCount(databases.length)} hint={t('dbs.databases.hint')} />
            <Stat
              label={t('dbs.stat.time')}
              value={formatDurationNs(totals.time)}
              hint={t('dbs.stat.time.hint')}
            />
            <Stat
              label={t('dbs.stat.load')}
              value={formatRate(totals.rate)}
              hint={t('dbs.stat.load.hint', { count: formatCount(totals.calls) })}
            />
            <Stat
              label={t('dbs.stat.errors')}
              value={formatPercent(totals.calls > 0 ? totals.errors / totals.calls : 0)}
              hint={t('dbs.stat.errors.hint', { count: formatCount(totals.errors) })}
              tone={totals.errors > 0 ? 'error' : 'ok'}
            />
            <Stat
              label={t('dbs.loops')}
              value={formatCount(loops)}
              hint={t('dbs.loops.hint', { count: LOOP_CALLS })}
              tone={loops > 0 ? 'warn' : 'ok'}
            />
            <Stat
              label={t('dbs.changed')}
              value={formatCount(counts.slower + counts.amplified + counts.failing)}
              hint={t('dbs.changed.hint', { slower: counts.slower, amplified: counts.amplified, failing: counts.failing })}
              tone={counts.failing > 0 ? 'critical' : counts.slower + counts.amplified > 0 ? 'warn' : 'ok'}
            />
          </div>

          <Sections
            label={t('dbs.title')}
            sections={[
              {
                id: 'dashboard',
                label: t('map.tab.dashboard'),
                count: databases.length,
                content: (
                  <>
                    {databases.length > 0 && (
                      <Panel title={t('dbs.share')} subtitle={t('dbs.share.hint')}>
                        <TimeShare rows={databases} search={search} />
                      </Panel>
                    )}

                    <Panel
                      title={t('dbs.databases')}
                      subtitle={t('dbs.databases.subtitle')}
                      actions={databases.length > 0 ? <NameSearch label={t('list.filter.search')} /> : undefined}
                      flush
                    >
                      {databases.length === 0 ? (
                        <EmptyState title={t('dbs.databases.none')} />
                      ) : (
                        <DatabaseTable
                          rows={databases.filter((db) => matchesName(query, db.name, db.technology ?? '', db.connection_type ?? ''))}
                          search={search}
                        />
                      )}
                    </Panel>
                  </>
                ),
              },
              {
                id: 'statements',
                label: t('dbs.statements'),
                count: statements.length,
                content: (
                  <Panel title={t('dbs.statements')} subtitle={t('dbs.statements.subtitle')} flush>
                    <div className="tx-toolbar">
                      <div className="tx-levels" role="group" aria-label={t('dbs.filter')}>
                        <button
                          type="button"
                          className={verdict === '' ? 'tx-level is-active' : 'tx-level'}
                          aria-pressed={verdict === ''}
                          onClick={() => setVerdict('')}
                        >
                          {t('txs.level.all')} <span className="num">{statements.length}</span>
                        </button>
                        {VERDICTS.map((value) => (
                          <button
                            key={value}
                            type="button"
                            className={verdict === value ? 'tx-level is-active' : 'tx-level'}
                            aria-pressed={verdict === value}
                            disabled={counts[value] === 0 && verdict !== value}
                            onClick={() => setVerdict(verdict === value ? '' : value)}
                          >
                            {t(`dbs.verdict.${value}`)} <span className="num">{counts[value]}</span>
                          </button>
                        ))}
                      </div>
                    </div>
                    {shown.length === 0 ? (
                      <EmptyState title={t('dbs.statements.none')} hint={t('dbs.statements.none.hint')} />
                    ) : (
                      <StatementTable rows={shown} search={search} />
                    )}
                  </Panel>
                ),
              },
              // What else the services call: caches, brokers, outside APIs.
              { id: 'backends', label: t('nav.remote'), content: <BackendsSection /> },
            ]}
          />
        </>
      )}
    </>
  )
}

/** Where the database time goes, as bars: the one picture that answers "which
 *  database is costing us" before any table is read. Ranked by time waited,
 *  not by latency — see BackendsSection. */
function TimeShare({ rows, search }: { rows: Database[]; search: string }) {
  const t = useT()
  const top = [...rows].sort((a, b) => b.total_ns - a.total_ns).slice(0, 8)
  const max = Math.max(1, ...top.map((db) => db.total_ns))
  const total = rows.reduce((sum, db) => sum + db.total_ns, 0) || 1
  return (
    <ul className="db-share">
      {top.map((db) => {
        const health = db.saturated ? 'critical' : healthOf(db)
        return (
          <li key={db.name}>
            <Link className="db-share-name" to={backendHref(db.name, search)}>
              <StatusDot health={health} />
              {db.name}
              <span className="cell-sub">{db.technology || db.connection_type}</span>
            </Link>
            <span className="db-share-track">
              <span className="db-share-bar" style={{ width: `${(db.total_ns / max) * 100}%`, background: HEALTH_VAR[health] }} />
            </span>
            <span className="num">{formatPercent(db.total_ns / total)}</span>
            <span className="num cell-sub" title={t('dbs.column.time')}>
              {formatDurationNs(db.total_ns)}
            </span>
            <span className="num cell-sub" title="p95">
              p95 {formatDurationNs(db.latency.p95_ns)}
            </span>
          </li>
        )
      })}
    </ul>
  )
}

function DatabaseTable({ rows, search }: { rows: Database[]; search: string }) {
  const t = useT()
  const columns: Column<Database>[] = [
    {
      key: 'name',
      header: t('dbs.column.database'),
      compare: (a, b) => a.name.localeCompare(b.name),
      render: (db) => (
        <span className="tx-row-name">
          <StatusDot health={db.saturated ? 'critical' : healthOf(db)} />
          <span className="tx-row-text">
            <Link className="cell-link" to={backendHref(db.name, search)}>
              {db.name}
            </Link>
            <span className="cell-sub">{db.technology || db.connection_type}</span>
          </span>
        </span>
      ),
    },
    {
      key: 'time',
      header: t('dbs.column.time'),
      numeric: true,
      align: 'right',
      compare: (a, b) => a.total_ns - b.total_ns,
      render: (db) => formatDurationNs(db.total_ns),
    },
    {
      key: 'rate',
      header: t('txs.column.rate'),
      numeric: true,
      align: 'right',
      compare: (a, b) => a.calls - b.calls,
      render: (db) => formatRate(db.calls_per_sec),
    },
    {
      key: 'p95',
      header: 'p95',
      numeric: true,
      align: 'right',
      compare: (a, b) => a.latency.p95_ns - b.latency.p95_ns,
      render: (db) => formatDurationNs(db.latency.p95_ns),
    },
    {
      key: 'errors',
      header: t('txs.column.errors'),
      numeric: true,
      align: 'right',
      compare: (a, b) => a.error_rate - b.error_rate,
      render: (db) => <span className={db.errors > 0 ? 'cell-bad' : undefined}>{formatPercent(db.error_rate)}</span>,
    },
    {
      key: 'pool',
      drop: 1,
      header: t('dbs.column.pool'),
      numeric: true,
      align: 'right',
      compare: (a, b) => (a.pool_utilisation ?? 0) - (b.pool_utilisation ?? 0),
      render: (db) =>
        db.pool_utilisation ? (
          <span className={db.pool_utilisation >= 0.85 ? 'cell-bad' : undefined} title={t('dbs.column.pool.hint')}>
            {formatPercent(db.pool_utilisation)}
          </span>
        ) : (
          <span className="cell-sub" title={t('dbs.column.pool.none')}>
            —
          </span>
        ),
    },
    {
      key: 'callers',
      grow: true,
      header: t('dbs.column.callers'),
      render: (db) => <span className="cell-sub">{(db.callers ?? []).join(' · ') || '—'}</span>,
    },
  ]
  return (
    <DataTable
      caption={t('dbs.databases')}
      columns={columns}
      rows={rows}
      rowKey={(db) => db.name}
      initialSort={{ key: 'time', direction: 'desc' }}
    />
  )
}

function StatementTable({ rows, search }: { rows: DatabaseStatement[]; search: string }) {
  const t = useT()
  const columns: Column<DatabaseStatement>[] = [
    {
      key: 'statement',
      grow: true,
      header: t('dbs.column.statement'),
      compare: (a, b) => a.statement.localeCompare(b.statement),
      render: (row) => (
        <span className="db-statement">
          <span className="db-statement-text">
            <code title={row.statement}>
              <Highlighted text={row.statement} lang="sql" />
            </code>
            {/* The shape, literals already collapsed to `?`: what a DBA needs to
                find it in pg_stat_statements, and no customer's data. */}
            <CopyButton text={row.statement} className="db-statement-copy" />
          </span>
          <span className="cell-sub">
            <Link className="cell-link" to={{ pathname: `/services/${encodeURIComponent(row.service)}`, search }}>
              {row.service}
            </Link>
            {' → '}
            <Link className="cell-link" to={backendHref(row.dependency, search)}>
              {row.dependency}
            </Link>
          </span>
          {(row.verdicts ?? []).length > 0 && (
            <span className="db-verdicts" title={row.summary}>
              {row.verdicts!.map((v) => (
                <span key={v} className={`db-verdict db-verdict-${v}`}>
                  {t(`dbs.verdict.${v}`)}
                </span>
              ))}
            </span>
          )}
        </span>
      ),
    },
    {
      key: 'perRequest',
      drop: 2,
      header: t('dbs.column.perRequest'),
      numeric: true,
      align: 'right',
      compare: (a, b) => a.calls_per_request - b.calls_per_request,
      render: (row) => (
        <span
          className={row.calls_per_request >= LOOP_CALLS ? 'tx-loop' : undefined}
          title={row.calls_per_request >= LOOP_CALLS ? t('txv.hotspots.loop') : undefined}
        >
          {formatDecimal(row.calls_per_request, 1)}×
        </span>
      ),
    },
    {
      key: 'calls',
      drop: 1,
      header: t('dbs.column.calls'),
      numeric: true,
      align: 'right',
      compare: (a, b) => a.calls - b.calls,
      render: (row) => formatCount(row.calls),
    },
    {
      key: 'p95',
      header: 'p95',
      numeric: true,
      align: 'right',
      compare: (a, b) => a.p95_ns - b.p95_ns,
      render: (row) => (
        <span title={row.baseline_p95_ns ? t('dbs.before', { value: formatDurationNs(row.baseline_p95_ns) }) : undefined}>
          {formatDurationNs(row.p95_ns)}
          {row.latency_ratio && row.latency_ratio >= 1.5 ? (
            <span className="cell-bad"> {formatDecimal(row.latency_ratio, 1)}×</span>
          ) : null}
        </span>
      ),
    },
    {
      key: 'graded',
      header: t('dbs.column.graded'),
      numeric: true,
      align: 'right',
      // Worst first: one stalled call outranks any number of merely slow ones.
      compare: (a, b) => a.stalled - b.stalled || a.very_slow - b.very_slow || a.slow - b.slow,
      render: (row) =>
        row.slow + row.very_slow + row.stalled === 0 ? (
          <span className="cell-sub">—</span>
        ) : (
          <span className="db-grades">
            {GRADED.filter((grade) => row[grade] > 0).map((grade) => (
              <span key={grade} className="db-grade" style={{ color: GRADE_VAR[grade] }} title={t(`insight.category.${grade}`)}>
                {formatCount(row[grade])} {t(`insight.category.${grade}`).toLowerCase()}
              </span>
            ))}
          </span>
        ),
    },
    {
      key: 'errors',
      header: t('txs.column.errors'),
      numeric: true,
      align: 'right',
      compare: (a, b) => a.error_rate - b.error_rate,
      render: (row) => <span className={row.errors > 0 ? 'cell-bad' : undefined}>{formatPercent(row.error_rate)}</span>,
    },
    {
      key: 'trace',
      header: t('dbs.column.trace'),
      render: (row) =>
        row.sample_trace ? (
          <Link className="cell-link" to={`/traces/${row.sample_trace}`}>
            {t('dbs.slowest')}
          </Link>
        ) : (
          <span className="cell-sub">—</span>
        ),
    },
  ]
  return (
    <DataTable
      caption={t('dbs.statements')}
      columns={columns}
      rows={rows}
      rowKey={(row) => `${row.service}|${row.dependency}|${row.statement}`}
    />
  )
}
