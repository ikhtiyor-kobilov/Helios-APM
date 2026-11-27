import { QuickOpen, transactionLinks } from '../windows/QuickOpen'
import { useMemo } from 'react'
import { Link, useLocation, useNavigate, useSearchParams } from 'react-router'

import { ApiError, createTransactionRule, getTransactionDetail, getTransactionSeries, getTransactions } from '../lib/api'
import { fillTransactionPoints } from '../charts/buckets'
import type { ErrorClass, TransactionHotspot, TransactionLevel, TransactionReason, TransactionSnapshot } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useAuth } from '../auth/AuthProvider'
import { useQueryState, useWindowResolver } from '../state/query'
import { sampleLabel } from '../transactions/sampleLabel'
import { useT } from '../i18n/I18nProvider'
import { useSay } from '../i18n/phrase'
import { TimeSeriesChart } from '../charts/TimeSeriesChart'
import { ErrorLocation } from '../analysis/ErrorLocation'
import { DataTable } from '../ui/DataTable'
import type { Column } from '../ui/DataTable'
import { Delta } from '../ui/Delta'
import { useConfirm } from '../ui/Confirm'
import { useToast } from '../ui/Toast'
import { EmptyState, ErrorState, PageHeader, Panel, Pill, Spinner, Stat, StatusDot } from '../ui/primitives'
import { formatClock, formatCount, formatDurationNs, formatPercent, formatRate, formatRelative, formatDecimal } from '../lib/format'
import { TransactionFlow } from '../transactions/TransactionFlow'
import { ScorecardChart } from '../transactions/ScorecardChart'
import { ThresholdsEditor } from '../transactions/ThresholdsEditor'
import { TxHealthBar } from '../transactions/TxHealthBar'
import { TX_LEVEL_HEALTH, backendHref, levelOf, reasonParams } from '../transactions/status'
import { txSegments } from '../map/txHealth'
import { Sections } from '../ui/Sections'
import { SlowMethods } from '../transactions/SlowMethods'
import { REPEATED_CALLS, hotspotReading } from '../transactions/hotspotReading'
import '../transactions/transactions.css'
import './routes.css'

/*
 * One business transaction: the verdict and its numbers on top, and a tab per
 * question under them, in the order it is investigated.
 *
 *   1. Dashboard: the scorecard over time, load and errors.
 *   2. Response time against what it normally costs.
 *   3. Its own flow map: which tiers it crossed, and where the time goes.
 *   4. The traces worth opening, and what failed inside it.
 *   5. Its thresholds, and what has been promised about it.
 *
 * Everything below the verdict is read from the same window, so a spike on a
 * chart, a red box on the flow and a row in the errors table are the same
 * event seen three ways rather than three queries that happen to agree.
 */

const LOAD = 'var(--solar-500)'
const LATENCY = 'var(--plasma-500)'
const ERRORS = 'var(--error)'

export function TransactionView() {
  const t = useT()
  const { can } = useAuth()
  const confirm = useConfirm()
  const toast = useToast()
  const navigate = useNavigate()
  const [params] = useSearchParams()
  const { search } = useLocation()
  const resolveWindow = useWindowResolver()
  const { range, env, refresh } = useQueryState()

  const service = params.get('service') ?? ''
  const name = params.get('name') ?? ''
  const valid = service !== '' && name !== ''

  const summary = useResource(
    (signal) =>
      valid ? getTransactions({ ...resolveWindow(), service, name, limit: 1 }, signal) : Promise.resolve(null),
    [range.id, env, service, name],
    refresh.ms,
  )
  const series = useResource(
    (signal) =>
      valid ? getTransactionSeries({ ...resolveWindow(), service, name, step: range.step }, signal) : Promise.resolve(null),
    [range.id, env, service, name],
    refresh.ms,
  )
  const detail = useResource(
    (signal) => (valid ? getTransactionDetail({ ...resolveWindow(), service, name }, signal) : Promise.resolve(null)),
    [range.id, env, service, name],
    refresh.ms,
  )

  const tx = summary.data?.transactions?.[0]
  const level = tx ? levelOf(tx) : 'unknown'

  const chart = useMemo(() => {
    // The whole window: quiet minutes are zero calls at their own time.
    const points = series.data ? fillTransactionPoints(series.data) : []
    const measured = <T,>(pick: (index: number) => T) => points.map((point, index) => (point.calls > 0 ? pick(index) : null))
    return {
      timestamps: points.map((point) => point.timestamp),
      rate: points.map((point) => point.calls_per_sec),
      errorRate: measured((index) => points[index]!.error_rate),
      p50: measured((index) => points[index]!.latency.p50_ns),
      p95: measured((index) => points[index]!.latency.p95_ns),
      p99: measured((index) => points[index]!.latency.p99_ns),
    }
  }, [series.data])

  const experience = useMemo(() => {
    if (!tx) return null
    const segments = txSegments(tx)
    if (segments.length === 0) return null
    return segments.find((segment) => segment.state === 'normal')?.share ?? 0
  }, [tx])

  if (!valid) {
    return (
      <>
        <PageHeader title={t('txs.title')} />
        <Panel>
          <EmptyState title={t('txv.missing')} hint={<Link to={{ pathname: '/transactions', search }}>{t('txv.back')}</Link>} />
        </Panel>
      </>
    )
  }

  const thresholds = series.data?.health
  const mapSearch = (() => {
    const next = new URLSearchParams(search)
    next.delete('name')
    next.delete('service')
    next.set('tx', `${service}|${name}`)
    return `?${next.toString()}`
  })()
  const serviceSearch = (() => {
    const next = new URLSearchParams(search)
    next.delete('name')
    next.delete('service')
    return `?${next.toString()}`
  })()

  // Excluding is reversible from the list page, so it asks once and goes back
  // there: the next thing anybody does after excluding a transaction is look
  // at the list without it.
  async function exclude() {
    const yes = await confirm({
      title: t('txrules.exclude.title', { name }),
      body: t('txrules.exclude.body', { service }),
      confirmLabel: t('txrules.exclude'),
    })
    if (!yes) return
    try {
      await createTransactionRule({ service, pattern: name })
      toast.ok(t('txrules.added', { pattern: name }))
      void navigate({ pathname: '/transactions', search: serviceSearch })
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('txrules.error'))
    }
  }

  return (
    <>
      <PageHeader
        title={<span className="tx-title">{name}</span>}
        meta={
          <>
            {tx && (
              <span className={`tx-verdict tx-verdict-${level}`}>
                <StatusDot health={TX_LEVEL_HEALTH[level]} />
                {t(`txs.level.${level}`)}
              </span>
            )}
            <Link className="pill-link" to={{ pathname: `/services/${encodeURIComponent(service)}`, search: serviceSearch }}>
              <Pill title={t('txv.entry.hint')}>{t('txv.entry', { service })}</Pill>
            </Link>
            <span>{range.label.toLowerCase()}</span>
            {tx?.services && <span>{t('txv.tiers', { count: tx.services.length })}</span>}
          </>
        }
        actions={
          <>
            <Link className="button" to={{ pathname: '/transactions', search: serviceSearch }}>
              {t('txv.all')}
            </Link>
            <Link className="button" to={{ pathname: '/map', search: mapSearch }}>
              {t('txv.onMap')}
            </Link>
            {can('services:write') && (
              <button type="button" className="button" onClick={() => void exclude()}>
                {t('txrules.exclude')}
              </button>
            )}
          </>
        }
      />

      <QuickOpen links={transactionLinks(service, name)} />

      {summary.error ? (
        <Panel>
          <ErrorState error={summary.error} onRetry={summary.reload} />
        </Panel>
      ) : summary.loading && !tx ? (
        <Panel>
          <Spinner label={t('map.txdetail.loading')} />
        </Panel>
      ) : !tx ? (
        <Panel>
          <EmptyState title={t('txv.none', { name })} hint={t('txv.none.hint')} />
        </Panel>
      ) : (
        <>
          <Verdict level={level} reasons={tx.status?.reasons ?? []} />

          <div className="stat-row">
            <Stat
              label={t('txs.stat.load')}
              value={
                <>
                  {formatRate(tx.calls_per_sec)}
                  <Delta now={tx.calls} before={tx.previous?.calls} unit="ratio" polarity="neutral" metric={t('txs.stat.load')} />
                </>
              }
              hint={t('txs.stat.calls', { count: formatCount(tx.calls) })}
            />
            <Stat
              label={t('txs.stat.errors')}
              value={
                <>
                  {formatPercent(tx.error_rate)}
                  <Delta now={tx.error_rate} before={tx.previous?.error_rate} unit="points" polarity="up-is-bad" metric={t('txs.stat.errors')} />
                </>
              }
              hint={t('txs.stat.failed', { count: formatCount(tx.errors) })}
              tone={tx.error_rate >= 0.1 ? 'critical' : tx.error_rate >= 0.02 ? 'warn' : undefined}
            />
            <Stat
              label="p95"
              value={
                <>
                  {formatDurationNs(tx.latency.p95_ns)}
                  <Delta now={tx.latency.p95_ns} before={tx.previous?.latency.p95_ns} unit="ratio" polarity="up-is-bad" metric="p95" />
                </>
              }
              hint={`p50 ${formatDurationNs(tx.latency.p50_ns)} · p99 ${formatDurationNs(tx.latency.p99_ns)}`}
            />
            <Stat
              label={t('txs.stat.experience')}
              value={experience === null ? '—' : formatPercent(experience)}
              hint={
                tx.health?.baseline_ns
                  ? t('txv.baseline', { duration: formatDurationNs(tx.health.baseline_ns) })
                  : t('txs.stat.experience.hint')
              }
            />
          </div>

          {/* a classic APM's business transaction dashboard: the verdict and the
              numbers above stay, and each question is a tab under them. */}
          <Sections
            label={name}
            sections={[
              {
                id: 'dashboard',
                label: t('map.tab.dashboard'),
                content: (
                  <>
                    <Panel title={t('txv.score')} subtitle={t('txv.score.hint')} actions={<TxHealthBar tx={tx} />}>
                      <SeriesBody resource={series}>
                        <ScorecardChart points={series.data?.points ?? []} />
                      </SeriesBody>
                    </Panel>
                    <div className="chart-grid-2">
                      <Panel title={t('txv.load')} subtitle={t('txv.load.hint')}>
                        <SeriesBody resource={series}>
                          <TimeSeriesChart
                            label={t('txv.load.label', { name })}
                            timestamps={chart.timestamps}
                            format={formatRate}
                            series={[{ id: 'rate', label: t('txs.stat.load'), values: chart.rate, color: LOAD, kind: 'area' }]}
                          />
                        </SeriesBody>
                      </Panel>
                      <Panel title={t('txv.errors')} subtitle={t('txv.errors.hint')}>
                        <SeriesBody resource={series}>
                          <TimeSeriesChart
                            label={t('txv.errors.label', { name })}
                            timestamps={chart.timestamps}
                            format={formatPercent}
                            reference={{ value: 0.02, label: t('txv.errors.reference') }}
                            series={[{ id: 'errors', label: t('txs.stat.errors'), values: chart.errorRate, color: ERRORS, kind: 'area' }]}
                          />
                        </SeriesBody>
                      </Panel>
                    </div>
                  </>
                ),
              },
              {
                id: 'latency',
                label: t('txv.latency'),
                content: (
                  <Panel title={t('txv.latency')} subtitle={t('txv.latency.hint')}>
                    <SeriesBody resource={series}>
                      <TimeSeriesChart
                        label={t('txv.latency.label', { name })}
                        height={200}
                        timestamps={chart.timestamps}
                        format={formatDurationNs}
                        // The slow threshold, not an arbitrary SLA: three times what
                        // this transaction normally costs, which is where the
                        // scorecard above starts counting a call as slow.
                        {...(thresholds?.slow_ns
                          ? { reference: { value: thresholds.slow_ns, label: t('txv.latency.slow', { duration: formatDurationNs(thresholds.slow_ns) }) } }
                          : {})}
                        band={{ label: 'p50–p99', lower: chart.p50, upper: chart.p99, color: LATENCY }}
                        series={[
                          { id: 'p95', label: 'p95', values: chart.p95, color: LATENCY },
                          { id: 'p50', label: 'p50', values: chart.p50, color: LATENCY, weight: 'soft' },
                          { id: 'p99', label: 'p99', values: chart.p99, color: LATENCY, weight: 'soft' },
                        ]}
                      />
                    </SeriesBody>
                  </Panel>
                ),
              },
              {
                id: 'flow',
                label: t('txs.flow.title'),
                content: (
                  <>
                    <Panel
                      title={t('txs.flow.title')}
                      subtitle={detail.data ? sampleLabel(t, detail.data) : t('txs.flow.hint')}
                    >
                      {detail.loading && !detail.data ? (
                        <Spinner label={t('map.txdetail.loading')} />
                      ) : detail.error ? (
                        <ErrorState error={detail.error} onRetry={detail.reload} />
                      ) : !detail.data || detail.data.sampled === 0 ? (
                        <EmptyState title={t('map.txdetail.none')} hint={t('map.txdetail.none.hint')} />
                      ) : detail.data.flow.length === 0 ? (
                        <EmptyState title={t('txs.flow.single', { service })} hint={t('txs.flow.single.hint')} />
                      ) : (
                        <TransactionFlow
                          entry={service}
                          entryErrorRate={tx.error_rate}
                          edges={detail.data.flow}
                          hotspots={detail.data.hotspots}
                        />
                      )}
                    </Panel>
                    {detail.data && detail.data.sampled > 0 && (
                      <Panel title={t('map.txdetail.hotspots')} subtitle={t('txv.hotspots.hint')} flush>
                        <HotspotVerdict rows={detail.data.hotspots} search={serviceSearch} />
                        <HotspotTable rows={detail.data.hotspots} search={serviceSearch} />
                      </Panel>
                    )}
                  </>
                ),
              },
              {
                id: 'snapshots',
                label: t('map.tab.snapshots'),
                count: detail.data?.snapshots.length,
                content: (
                  <>
                    <SlowMethods service={service} name={name} />
                    <Panel title={t('map.txdetail.snapshots')} subtitle={t('txv.snapshots.hint')} flush>
                      {detail.data && detail.data.sampled > 0 ? <SnapshotTable rows={detail.data.snapshots} /> : <EmptyState title={t('map.txdetail.snapshots.none')} />}
                    </Panel>
                  </>
                ),
              },
              {
                id: 'errors',
                label: t('map.tab.errors'),
                count: detail.data?.errors.length,
                content: (
                  <Panel title={t('txv.errorClasses')} subtitle={t('txv.errorClasses.hint')} flush>
                    {detail.data && detail.data.sampled > 0 ? <ErrorTable rows={detail.data.errors} /> : <EmptyState title={t('txv.errorClasses.none')} />}
                  </Panel>
                ),
              },
              {
                id: 'rules',
                label: t('section.rules'),
                content: (
                  <>
                    <ThresholdsEditor
                      service={service}
                      name={name}
                      health={series.data?.health}
                      mayEdit={can('services:write')}
                      onChange={() => {
                        series.reload()
                        summary.reload()
                      }}
                    />
                  </>
                ),
              },
            ]}
          />
        </>
      )}
    </>
  )
}

/** The verdict as sentences. Nothing is red here without the rule and the
 *  numbers that made it red. */
function Verdict({ level, reasons }: { level: TransactionLevel; reasons: TransactionReason[] }) {
  const t = useT()
  if (level === 'normal') {
    return (
      <div className="tx-banner tx-banner-normal" role="status">
        <strong>{t('txv.verdict.normal')}</strong>
        <span>{t('txv.verdict.normal.hint')}</span>
      </div>
    )
  }
  return (
    <div className={`tx-banner tx-banner-${level}`} role="status">
      <strong>{t(`txv.verdict.${level}`)}</strong>
      <ul>
        {reasons.map((reason) => (
          <li key={reason.code}>
            <span className={`tx-reason-level tx-reason-${reason.level}`}>{t(`txs.level.${reason.level}`)}</span>
            {t(`txs.reason.${reason.code}`, reasonParams(reason))}
          </li>
        ))}
      </ul>
    </div>
  )
}

function SeriesBody({
  resource,
  children,
}: {
  resource: { loading: boolean; error: Error | null; reload: () => void; data: { points: unknown[] } | null }
  children: React.ReactNode
}) {
  const t = useT()
  if (resource.loading && !resource.data) return <Spinner label={t('series.loading')} />
  if (resource.error) return <ErrorState error={resource.error} onRetry={resource.reload} />
  if ((resource.data?.points.length ?? 0) === 0) {
    return <EmptyState title={t('series.empty.title')} hint={t('series.empty.hint')} />
  }
  return <>{children}</>
}

/*
 * The breakdown read out: the place that holds most of the time, which side it
 * is on, and what to do there. Nothing when no place holds most of it.
 */
function HotspotVerdict({ rows, search }: { rows: TransactionHotspot[]; search: string }) {
  const t = useT()
  const { search: here } = useLocation()
  const reading = hotspotReading(rows)
  if (!reading) return null
  const { row } = reading
  const share = formatPercent(row.share)
  const snapshots = new URLSearchParams(here)
  snapshots.set('tab', 'snapshots')

  let text: string
  let next: { to: string | { pathname: string; search: string }; label: string }
  switch (reading.kind) {
    case 'repeated':
      text = t('txv.reading.repeated', { operation: row.operation, service: row.service, count: timesOf(row.per_transaction), share })
      next = { to: `?${snapshots.toString()}`, label: t('map.tab.snapshots') }
      break
    case 'waiting': {
      const target = row.backend || row.service
      text = t('txv.reading.waiting', { share, target, operation: row.operation })
      next = {
        to: row.backend ? backendHref(row.backend, search) : { pathname: `/services/${encodeURIComponent(row.service)}`, search },
        label: `${t('txv.reading.open')} ${target}`,
      }
      break
    }
    default:
      text = t('txv.reading.own', { share, operation: row.operation })
      next = { to: `?${snapshots.toString()}`, label: t('map.tab.snapshots') }
  }

  return (
    <div className="tx-reading" role="note">
      <p className="tx-reading-what">{text}</p>
      <p className="tx-reading-fix">
        {t(`txv.reading.${reading.kind}.fix`)} <Link to={next.to}>{next.label}</Link>
      </p>
    </div>
  )
}

/** "25 times", "2,5 times": the decimal only where there is one. */
function timesOf(count: number): string {
  const tenths = Math.round(count * 10) / 10
  return Number.isInteger(tenths) ? formatCount(tenths) : formatDecimal(tenths, 1)
}

function HotspotTable({ rows, search }: { rows: TransactionHotspot[]; search: string }) {
  const t = useT()
  if (rows.length === 0) return <EmptyState title={t('txv.hotspots.none')} />

  const columns: Column<TransactionHotspot>[] = [
    {
      key: 'operation',
      grow: true,
      header: t('column.operation'),
      compare: (a, b) => a.operation.localeCompare(b.operation),
      render: (row) => (
        <span className="tx-hot">
          <span className="tx-hot-bar" aria-hidden="true">
            <i style={{ width: `${Math.max(row.share * 100, 1)}%` }} />
          </span>
          <span className="cell-service">
            <span className="cell-name" title={row.operation}>
              {row.operation}
            </span>
            <Link
              className="cell-sub"
              to={
                row.backend && row.kind === 'client'
                  ? backendHref(row.backend, search)
                  : { pathname: `/services/${encodeURIComponent(row.service)}`, search }
              }
            >
              {row.backend && row.kind === 'client' ? row.backend : row.service}
            </Link>
          </span>
        </span>
      ),
    },
    {
      key: 'share',
      header: t('txv.hotspots.share'),
      numeric: true,
      align: 'right',
      compare: (a, b) => a.share - b.share,
      render: (row) => formatPercent(row.share),
    },
    {
      key: 'avg',
      header: t('txv.hotspots.avg'),
      numeric: true,
      align: 'right',
      compare: (a, b) => a.avg_ns - b.avg_ns,
      render: (row) => formatDurationNs(row.avg_ns),
    },
    {
      key: 'per',
      header: t('txv.hotspots.calls'),
      numeric: true,
      align: 'right',
      compare: (a, b) => a.per_transaction - b.per_transaction,
      render: (row) => (
        <span className={row.per_transaction >= REPEATED_CALLS ? 'tx-loop' : undefined} title={row.per_transaction >= REPEATED_CALLS ? t('txv.hotspots.loop') : undefined}>
          {formatDecimal(row.per_transaction, 1)}×
        </span>
      ),
    },
    {
      key: 'errors',
      header: t('txs.flow.errors'),
      numeric: true,
      align: 'right',
      compare: (a, b) => a.errors - b.errors,
      render: (row) => <span className={row.errors > 0 ? 'cell-bad' : undefined}>{formatCount(row.errors)}</span>,
    },
  ]

  return (
    <DataTable
      caption={t('map.txdetail.hotspots')}
      columns={columns}
      rows={rows}
      rowKey={(row) => `${row.service}|${row.operation}|${row.kind}`}
      initialSort={{ key: 'share', direction: 'desc' }}
    />
  )
}


function SnapshotTable({ rows }: { rows: TransactionSnapshot[] }) {
  const t = useT()
  if (rows.length === 0) return <EmptyState title={t('map.txdetail.snapshots.none')} />

  const columns: Column<TransactionSnapshot>[] = [
    {
      key: 'start',
      header: t('traces.column.started'),
      numeric: true,
      compare: (a, b) => Date.parse(a.start) - Date.parse(b.start),
      render: (row) => (
        <span className="cell-service">
          <span className="cell-name">{formatClock(row.start)}</span>
          <span className={row.reason === 'failed' ? 'cell-bad' : 'cell-sub'}>{t(`map.txdetail.reason.${row.reason}`)}</span>
        </span>
      ),
    },
    {
      key: 'duration',
      header: t('txv.snapshots.duration'),
      numeric: true,
      align: 'right',
      compare: (a, b) => a.duration_ns - b.duration_ns,
      render: (row) => formatDurationNs(row.duration_ns),
    },
    {
      key: 'spans',
      header: t('txv.snapshots.spans'),
      numeric: true,
      align: 'right',
      compare: (a, b) => a.span_count - b.span_count,
      render: (row) => formatCount(row.span_count),
    },
    {
      key: 'errors',
      header: t('txs.flow.errors'),
      numeric: true,
      align: 'right',
      compare: (a, b) => a.error_count - b.error_count,
      render: (row) => <span className={row.error_count > 0 ? 'cell-bad' : undefined}>{formatCount(row.error_count)}</span>,
    },
  ]

  return (
    <DataTable
      caption={t('map.txdetail.snapshots')}
      columns={columns}
      rows={rows}
      rowKey={(row) => row.trace_id}
      // A snapshot is opened for where its time went, so it opens on the call tree.
      rowHref={(row) => `/traces/${row.trace_id}?view=callgraph`}
      linkLabel={(row) => `${t(`map.txdetail.reason.${row.reason}`)} ${formatClock(row.start)} ${formatDurationNs(row.duration_ns)}`}
    />
  )
}

function ErrorTable({ rows }: { rows: ErrorClass[] }) {
  const t = useT()
  const say = useSay()
  if (rows.length === 0) return <EmptyState title={t('txv.errorClasses.none')} />

  const columns: Column<ErrorClass>[] = [
    {
      key: 'what',
      grow: true,
      header: t('txv.errorClasses.what'),
      compare: (a, b) => (a.type ?? '').localeCompare(b.type ?? ''),
      render: (row) => (
        <span className="tx-error">
          <span className="cell-name">{row.type || t('txv.errorClasses.untyped')}</span>
          {/* The row's message is its key, a ? for every number: what is
              shown is the code in words, or the real message the row kept. */}
          {(row.plain || row.message) && (
            <span className="cell-sub tx-error-message" title={row.sample_message || row.message}>
              {row.plain ? say(row.plain) : row.sample_message || row.message}
            </span>
          )}
          <ErrorLocation failure={row} withStack={false} />
        </span>
      ),
    },
    {
      key: 'where',
      drop: 1,
      header: t('txv.errorClasses.where'),
      compare: (a, b) => a.service.localeCompare(b.service),
      render: (row) => (
        <span className="cell-service">
          <span className="cell-name">{row.service}</span>
          <span className="cell-sub" title={row.operation}>
            {row.operation}
          </span>
        </span>
      ),
    },
    {
      key: 'count',
      header: t('txv.errorClasses.count'),
      numeric: true,
      align: 'right',
      compare: (a, b) => a.occurrences - b.occurrences,
      render: (row) => formatCount(row.occurrences),
    },
    {
      key: 'last',
      header: t('txv.errorClasses.last'),
      numeric: true,
      align: 'right',
      compare: (a, b) => Date.parse(a.last_seen) - Date.parse(b.last_seen),
      render: (row) => formatRelative(row.last_seen),
    },
  ]

  return (
    <DataTable
      caption={t('txv.errorClasses')}
      columns={columns}
      rows={rows}
      rowKey={(row) => `${row.service}|${row.operation}|${row.type}|${row.message}`}
      rowHref={(row) => `/traces/${row.sample_trace}`}
      linkLabel={(row) => `${row.type || t('txv.errorClasses.untyped')} ${row.service}`}
      initialSort={{ key: 'count', direction: 'desc' }}
    />
  )
}
