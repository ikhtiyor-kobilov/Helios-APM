import { useMemo } from 'react'

import { getTransactions } from '../lib/api'
import type { BusinessTransaction } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useWindowResolver } from '../state/query'
import { useT } from '../i18n/I18nProvider'
import { Delta } from '../ui/Delta'
import { EmptyState, Spinner } from '../ui/primitives'
import { formatCount, formatDurationNs, formatPercent } from '../lib/format'
import { HEALTH_VAR, HEALTH_RANK, healthOf } from '../lib/health'
import { TX_STATE_VAR, txSegments } from './txHealth'
import type { TxSegment } from './txHealth'
import { SelectField } from '../ui/Field'

/*
 * What the system was asked to do, as opposed to what it did.
 *
 * Every other number on this page is a service's number. A service's numbers
 * cannot answer "is checkout working", because checkout is not a service: it is
 * a request that crosses eight of them, and each of those eight can be at
 * 99.9% while the thing the customer tried to do fails one time in fifty. The
 * arithmetic is unforgiving and it is the reason a map of healthy services
 * sits above a support queue full of complaints.
 *
 * So this is the same window measured end to end, one row per entry point,
 * from a rollup of root spans rather than from any service rollup. Selecting a
 * row lights the path it takes across the map above — which is the one join
 * between "what the business asked for" and "which box is red" that nothing
 * else on the page makes.
 *
 * The path column can be empty where the numbers are not: the services a
 * transaction crosses are known per trace, and traces are kept for a week,
 * while the measurements are kept for as long as an objective window. Past
 * that line the row says so rather than claiming a transaction that touches
 * nothing.
 */

/** How a reader wants this ordered depends on why they opened it, and the
 *  three reasons are the three columns. */
export type TransactionSort = 'busiest' | 'failing' | 'slowest'

export function isTransactionSort(value: string | null): value is TransactionSort {
  return value === 'busiest' || value === 'failing' || value === 'slowest'
}

interface Props {
  /** The selected transaction, as `service|name`, or null. */
  selected: string | null
  /** The path goes up with the selection. The page cannot work it out from the
   *  key alone — which services a transaction crosses is a fact about its
   *  traces, and only this table has read them. */
  onSelect: (key: string | null, services?: string[]) => void
  /** Hovering a row lights its path on the map without committing to it. */
  onHover: (services: string[] | null) => void
  sort: TransactionSort
  onSort: (sort: TransactionSort) => void
  refreshMs: number
}

export function transactionKey(tx: Pick<BusinessTransaction, 'service' | 'name'>): string {
  return `${tx.service}|${tx.name}`
}

export function sortTransactions(
  transactions: BusinessTransaction[],
  sort: TransactionSort,
): BusinessTransaction[] {
  const rows = [...transactions]
  switch (sort) {
    case 'failing':
      // By failures, not by failure rate: a 100% failing transaction nobody
      // runs is a test endpoint, and it must not sit above the one costing
      // real customers real orders.
      return rows.sort((a, b) => b.errors - a.errors || b.error_rate - a.error_rate)
    case 'slowest':
      return rows.sort((a, b) => b.latency.p95_ns - a.latency.p95_ns)
    default:
      return rows.sort((a, b) => b.calls - a.calls)
  }
}

export function MapTransactions({ selected, onSelect, onHover, sort, onSort, refreshMs }: Props) {
  const t = useT()
  const resolveWindow = useWindowResolver()

  const loaded = useResource(
    (signal) => getTransactions({ ...resolveWindow(), limit: 40 }, signal),
    [resolveWindow],
    refreshMs,
  )

  const rows = useMemo(
    () => sortTransactions(loaded.data?.transactions ?? [], sort),
    [loaded.data, sort],
  )

  return (
    <section
      className="map-transactions"
      aria-labelledby="map-transactions-title"
      onMouseLeave={() => onHover(null)}
    >
      <header className="map-transactions-head">
        <div>
          <h3 id="map-transactions-title" className="map-section-title">
            {t('map.tx.title')}
          </h3>
          <p className="map-section-hint">{t('map.tx.hint')}</p>
        </div>

        <SelectField
          label={t('map.tx.sort')}
          value={sort}
          onChange={(value) => onSort(isTransactionSort(value) ? value : 'busiest')}
          options={[
            { value: 'busiest', label: t('map.tx.sort.busiest') },
            { value: 'failing', label: t('map.tx.sort.failing') },
            { value: 'slowest', label: t('map.tx.sort.slowest') },
          ]}
        />
      </header>

      {loaded.loading ? (
        <Spinner label={t('map.tx.loading')} />
      ) : rows.length === 0 ? (
        <EmptyState title={t('map.tx.none')} hint={t('map.tx.none.hint')} />
      ) : (
        <div className="map-tx-scroll">
          <table className="map-tx-table">
            <caption className="sr-only">{t('map.tx.title')}</caption>
            <thead>
              <tr>
                <th scope="col">{t('map.tx.column.name')}</th>
                <th scope="col" className="num">
                  {t('map.tx.column.requests')}
                </th>
                <th scope="col" className="num">
                  {t('map.tx.column.failing')}
                </th>
                <th scope="col" className="num">
                  {t('map.tx.column.p95')}
                </th>
                <th scope="col">{t('map.tx.column.health')}</th>
                <th scope="col" className="num">
                  {t('map.tx.column.path')}
                </th>
              </tr>
            </thead>
            <tbody>
              {rows.map((tx) => {
                const key = transactionKey(tx)
                const health = healthOf(tx)
                return (
                  <tr
                    key={key}
                    className={selected === key ? 'map-tx-row is-selected' : 'map-tx-row'}
                    onMouseEnter={() => onHover(tx.services ?? [tx.service])}
                    onFocus={() => onHover(tx.services ?? [tx.service])}
                  >
                    <th scope="row">
                      <button
                        type="button"
                        className="map-tx-name"
                        aria-pressed={selected === key}
                        onClick={() =>
                          onSelect(selected === key ? null : key, tx.services ?? [tx.service])
                        }
                      >
                        <i
                          className="map-tx-dot"
                          style={{ background: HEALTH_VAR[health] }}
                          aria-hidden="true"
                        />
                        <span className="map-tx-op" title={tx.name}>
                          {tx.name}
                        </span>
                        <span className="map-tx-entry">{tx.service}</span>
                      </button>
                    </th>
                    <td className="num">
                      {formatCount(tx.calls)}
                      <Delta
                        now={tx.calls}
                        before={tx.previous?.calls}
                        unit="ratio"
                        polarity="neutral"
                        metric={t('map.tx.column.requests')}
                      />
                    </td>
                    <td className={tx.errors > 0 ? 'num cell-bad' : 'num'}>
                      {formatPercent(tx.error_rate)}
                      <Delta
                        now={tx.error_rate}
                        before={tx.previous?.error_rate}
                        unit="points"
                        polarity="up-is-bad"
                        metric={t('map.tx.column.failing')}
                      />
                    </td>
                    <td className="num">
                      {formatDurationNs(tx.latency.p95_ns)}
                      <Delta
                        now={tx.latency.p95_ns}
                        before={tx.previous?.latency.p95_ns}
                        unit="ratio"
                        polarity="up-is-bad"
                        metric={t('map.tx.column.p95')}
                      />
                    </td>
                    <td>
                      <TxHealthBar tx={tx} />
                    </td>
                    <td className="num" title={(tx.services ?? []).join(' · ')}>
                      {tx.services === undefined
                        ? t('map.tx.path.unknown')
                        : t('map.tx.path', {
                            services: tx.services.length,
                            spans: Math.round(tx.spans_per_call ?? 0),
                          })}
                    </td>
                  </tr>
                )
              })}
            </tbody>
          </table>
        </div>
      )}
    </section>
  )
}

/*
 * A row of calls rather than a percentile.
 *
 * The bar is the window's calls sorted into what happened to them, graded
 * against what this transaction itself normally costs. It is next to the p95
 * rather than instead of it because the two answer different questions: the
 * percentile says how slow the tail was, the bar says how many people were in
 * it.
 */
function TxHealthBar({ tx }: { tx: BusinessTransaction }) {
  const t = useT()
  const segments = txSegments(tx)

  if (segments.length === 0) {
    return <span className="map-tx-ungraded">{t('map.tx.health.none')}</span>
  }

  const describe = (segment: TxSegment) =>
    t('map.tx.health.segment', {
      state: t(`tx.state.${segment.state}`),
      count: formatCount(segment.count),
      share: formatPercent(segment.share),
    })

  // The baseline is part of the sentence: "slow" is three times what this
  // transaction usually costs, and without that number it is an opinion.
  const baseline = tx.health?.baseline_ns
    ? t('map.tx.health.baseline', { duration: formatDurationNs(tx.health.baseline_ns) })
    : ''
  const estimated = tx.health?.estimated ? t('map.tx.health.estimated') : ''
  const title = [...segments.map(describe), baseline, estimated].filter(Boolean).join(' · ')

  return (
    <span className="map-tx-health" title={title} aria-label={title}>
      {segments.map((segment) => (
        <i
          key={segment.state}
          className="map-tx-health-part"
          style={{ background: TX_STATE_VAR[segment.state], flexGrow: segment.share }}
          aria-hidden="true"
        />
      ))}
    </span>
  )
}

/** Worst first, for the sentence above the table. Exported because the page
 *  says how many transactions are failing and must count them the same way
 *  the rows are graded. */
export function worstTransaction(
  transactions: BusinessTransaction[],
): BusinessTransaction | undefined {
  return [...transactions].sort(
    (a, b) => HEALTH_RANK[healthOf(b)] - HEALTH_RANK[healthOf(a)] || b.errors - a.errors,
  )[0]
}
