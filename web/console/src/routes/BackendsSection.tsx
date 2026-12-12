import { useState } from 'react'
import { Link, useSearchParams } from 'react-router'
import { EdgeCharts } from '../insight/EdgePanel'
import { DatabaseActivity } from '../insight/DatabaseActivity'

import { getBackend, getBackends } from '../lib/api'
import type { Backend, BackendStatement } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useAppWindowResolver, useQueryState, useWindowResolver } from '../state/query'
import { useI18n, useT } from '../i18n/I18nProvider'
import { matchesName, useNameQuery } from '../ui/NameSearch'
import { Delta } from '../ui/Delta'
import { EmptyState, ErrorState, Panel, Spinner } from '../ui/primitives'
import { formatClock, formatCount, formatDurationNs, formatPercent } from '../lib/format'
import { HEALTH_VAR, healthOf } from '../lib/health'
import '../ui/DataTable.css'
import './backends.css'
import { Highlighted } from '../ui/CodeBlock'
import { CopyButton } from '../ui/CopyButton'

/*
 * What the estate calls but does not run.
 *
 * A database is usually the busiest thing in a system and the only one with no
 * page of its own. That is why "the database is slow" is the most expensive
 * sentence in operations: it is said in every incident, it is occasionally
 * true, and nobody in the room can put a number on it. Everything here is that
 * number — measured from the calls made to it, because a thing that reports no
 * telemetry can be measured no other way.
 *
 * The list is ranked by time spent waiting rather than by latency. A 2ms cache
 * read taken a million times costs the estate more than a 4s report taken
 * twice, and a page ranked by the tail puts the report at the top and the
 * thing actually costing the afternoon twentieth.
 */

export function BackendsSection() {
  const t = useT()
  const { refresh } = useQueryState()
  const resolveWindow = useAppWindowResolver()
  const [params, setParams] = useSearchParams()
  const selected = params.get('backend')

  const loaded = useResource(
    (signal) => getBackends({ ...resolveWindow() }, signal),
    [resolveWindow],
    refresh.ms,
  )

  const backends = loaded.data?.backends ?? []
  // The page's own name filter: the same one on the databases page, so a
  // name typed there narrows both of its lists.
  const [query] = useNameQuery()
  const shown = backends.filter((backend) =>
    matchesName(query, backend.name, backend.technology, ...(backend.callers ?? [])),
  )

  const mostTime = Math.max(0, ...backends.map((backend) => backend.total_ns))

  return (
    <section className="backends-section" id="backends">
      <h2 className="section-title">{t('backends.title')}</h2>
      <p className="section-hint">{t('backends.subtitle')}</p>

      {loaded.error ? (
        <ErrorState error={loaded.error} />
      ) : loaded.loading && backends.length === 0 ? (
        <Spinner label={t('backends.loading')} />
      ) : backends.length === 0 ? (
        <EmptyState title={t('backends.none')} hint={t('backends.none.hint')} />
      ) : shown.length === 0 ? (
        <EmptyState title={t('list.filter.none')} />
      ) : (
        // One column until a backend is picked: a half-width table beside an
        // empty half is a page that looks unfinished.
        <div className={selected ? 'backends-layout has-detail' : 'backends-layout'}>
          <Panel title={t('backends.list')} subtitle={t('backends.list.hint')} flush>
            <div className="table-scroll">
              <table className="backends-table">
                <caption className="sr-only">{t('backends.list')}</caption>
                <thead>
                  <tr>
                    <th scope="col">{t('backends.column.name')}</th>
                    <th scope="col" className="num">
                      {t('backends.column.calls')}
                    </th>
                    <th scope="col" className="num">
                      {t('backends.column.failing')}
                    </th>
                    <th scope="col" className="num">
                      {t('backends.column.p95')}
                    </th>
                    <th scope="col" className="num">
                      {t('backends.column.total')}
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {shown.map((backend) => (
                    <BackendRow
                      key={backend.name}
                      backend={backend}
                      share={mostTime > 0 ? backend.total_ns / mostTime : 0}
                      selected={selected === backend.name}
                      onSelect={() =>
                        setParams(
                          (previous) => {
                            const next = new URLSearchParams(previous)
                            if (selected === backend.name) next.delete('backend')
                            else next.set('backend', backend.name)
                            return next
                          },
                          { replace: true },
                        )
                      }
                    />
                  ))}
                </tbody>
              </table>
            </div>
          </Panel>

          {selected && <BackendDetailPanel name={selected} refreshMs={refresh.ms} />}
        </div>
      )}
    </section>
  )
}

function BackendRow({
  backend,
  share,
  selected,
  onSelect,
}: {
  backend: Backend
  /** This backend's time against the busiest one's: where the time goes. */
  share: number
  selected: boolean
  onSelect: () => void
}) {
  const { t, tn } = useI18n()
  const health = healthOf(backend)

  return (
    <tr className={selected ? 'backends-row is-selected' : 'backends-row'}>
      <th scope="row">
        <button type="button" className="backends-name" aria-pressed={selected} onClick={onSelect}>
          <i className="backends-dot" style={{ background: HEALTH_VAR[health] }} aria-hidden="true" />
          <span>{backend.name}</span>
          {/* What the callers said it was. A row that reads `postgresql`
              rather than `orders-db` is a peer.service nobody set — the setup
              page says how, and until then every PostgreSQL in the estate is
              this one row. */}
          {backend.technology && <span className="backends-tech">{backend.technology}</span>}
        </button>
      </th>
      <td className="num">
        {formatCount(backend.calls)}
        <Delta
          now={backend.calls}
          before={backend.previous?.calls}
          unit="ratio"
          polarity="neutral"
          metric={t('backends.column.calls')}
        />
      </td>
      <td className={backend.errors > 0 ? 'num cell-bad' : 'num'}>
        {formatPercent(backend.error_rate)}
        <Delta
          now={backend.error_rate}
          before={backend.previous?.error_rate}
          unit="points"
          polarity="up-is-bad"
          metric={t('backends.column.failing')}
        />
      </td>
      <td className="num">
        {formatDurationNs(backend.latency.p95_ns)}
        <Delta
          now={backend.latency.p95_ns}
          before={backend.previous?.latency.p95_ns}
          unit="ratio"
          polarity="up-is-bad"
          metric={t('backends.column.p95')}
        />
      </td>
      <td className="num" title={(backend.callers ?? []).join(' · ')}>
        <span className="backends-time">
          <span className="magnitude-track" aria-hidden="true">
            <span className="magnitude-fill" style={{ width: `${Math.max(2, share * 100)}%` }} />
          </span>
          {formatDurationNs(backend.total_ns)}
        </span>
        <span className="backends-callers">
          {tn('backends.callers', (backend.callers ?? []).length)}
        </span>
      </td>
    </tr>
  )
}

export function BackendDetailPanel({ name, refreshMs }: { name: string; refreshMs: number }) {
  const t = useT()
  const resolveWindow = useWindowResolver()
  // Total time by default, because that is where the time goes; the tail on
  // request, because "which query is slow" is the other question asked here.
  const [order, setOrder] = useState<'total' | 'p95'>('total')

  const loaded = useResource(
    (signal) => getBackend(name, { ...resolveWindow() }, signal),
    [name, resolveWindow],
    refreshMs,
  )

  const detail = loaded.data
  const statements = [...(detail?.statements ?? [])].sort((a, b) =>
    order === 'p95' ? b.p95_ns - a.p95_ns : b.total_ns - a.total_ns,
  )
  return (
    <Panel title={name} subtitle={t('backends.detail.hint')}>
      {loaded.error ? (
        <ErrorState error={loaded.error} />
      ) : !detail ? (
        <Spinner label={t('backends.detail.loading')} />
      ) : (
        <>
          <h3 className="backends-heading">{t('backends.series.title')}</h3>
          <EdgeCharts server={name} />

          <h3 className="backends-heading">{t('backends.callers.title')}</h3>
          <ul className="backends-callers-list">
            {(detail.caller_detail ?? []).map((caller) => (
              <li key={caller.service}>
                <Link to={`/services/${encodeURIComponent(caller.service)}`}>{caller.service}</Link>
                <span className="num">{formatDurationNs(caller.total_ns)}</span>
                <span className="num">{t('backends.calls', { count: formatCount(caller.calls) })}</span>
              </li>
            ))}
          </ul>

          <h3 className="backends-heading">{t('backends.statements.title')}</h3>
          {statements.length > 1 && (
            <div className="segmented" role="group" aria-label={t('backends.statements.order')}>
              <button type="button" className="button" aria-pressed={order === 'total'} onClick={() => setOrder('total')}>
                {t('backends.statements.byTotal')}
              </button>
              <button type="button" className="button" aria-pressed={order === 'p95'} onClick={() => setOrder('p95')}>
                {t('backends.statements.bySlowest')}
              </button>
            </div>
          )}
          {/* The statements come from spans, which are kept for days where the
              rollups above them keep weeks. A month-long window showing a week
              of statements is honest only if it says so. */}
          {detail.statements_from && (
            <p className="backends-since">
              {t('backends.statements.since', { date: formatClock(detail.statements_from) })}
            </p>
          )}
          {statements.length === 0 ? (
            <p className="backends-since">{t('backends.statements.none')}</p>
          ) : (
            <ol className="backends-statements">
              {statements.map((statement) => (
                <Statement key={statement.statement} statement={statement} />
              ))}
            </ol>
          )}

          <DatabaseActivity name={name} refreshMs={refreshMs} />
        </>
      )}
    </Panel>
  )
}

function Statement({ statement }: { statement: BackendStatement }) {
  const t = useT()
  return (
    <li className="backends-statement">
      <span className="db-statement-text">
        <code title={statement.statement}>
          <Highlighted text={statement.statement} lang="sql" />
        </code>
        <CopyButton text={statement.statement} className="db-statement-copy" />
      </span>
      <span className="backends-statement-numbers">
        {/* Total first: the point of the list is where the time goes, and the
            slowest single statement is usually a nightly job nobody waits
            for. */}
        <span className="num">{formatDurationNs(statement.total_ns)}</span>
        <span className="num backends-faint">
          {t('backends.statement.each', {
            count: formatCount(statement.calls),
            avg: formatDurationNs(statement.avg_ns),
          })}
        </span>
        <span className="num backends-faint">{t('backends.statement.p95', { value: formatDurationNs(statement.p95_ns) })}</span>
        {statement.errors > 0 && (
          <span className="num cell-bad">
            {t('backends.statement.failed', { count: formatCount(statement.errors) })}
          </span>
        )}
      </span>
      {/* Which schema or topic, and which services: "orders-api sends this
          to the orders topic" is the sentence the reader is building. */}
      {(statement.database || (statement.services ?? []).length > 0) && (
        <span className="backends-faint">
          {statement.database && <code>{statement.database}</code>}{' '}
          {(statement.services ?? []).length > 0 &&
            t('backends.statement.from', { services: (statement.services ?? []).join(', ') })}
        </span>
      )}
    </li>
  )
}
