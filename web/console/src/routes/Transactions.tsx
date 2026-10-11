import { useMemo } from 'react'
import { Link, useLocation, useSearchParams } from 'react-router'

import { getTransactions } from '../lib/api'
import type { BusinessTransaction, TransactionLevel } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useQueryState, useWindowResolver } from '../state/query'
import { useT } from '../i18n/I18nProvider'
import { DataTable } from '../ui/DataTable'
import type { Column } from '../ui/DataTable'
import { Delta } from '../ui/Delta'
import { SelectField } from '../ui/Field'
import { EmptyState, ErrorState, PageHeader, Panel, Spinner, Stat, StatusDot } from '../ui/primitives'
import { formatCount, formatDurationNs, formatPercent, formatRate } from '../lib/format'
import { TxHealthBar } from '../transactions/TxHealthBar'
import { TX_LEVELS, TX_LEVEL_HEALTH, TX_LEVEL_RANK, byVerdict, levelOf, txHref, txKey } from '../transactions/status'
import { txSegments } from '../map/txHealth'
import '../transactions/transactions.css'
import './routes.css'

/*
 * Business transactions: what the system is asked to do, one row per thing.
 *
 * Every other list in the console is a list of services, and a service list
 * cannot answer the question a customer asks — "does checkout work?" —
 * because checkout is not a service. It is a request that crosses eight of
 * them, and all eight can be at 99.9% while one checkout in fifty fails. So
 * this is the same telemetry measured end to end from the root span: one row
 * per entry point, graded against what that transaction itself normally
 * costs, and given a verdict by rules that say which numbers made it red.
 *
 * Worst first by default. The list is opened to find the transaction that
 * needs somebody, and a list sorted by name makes the reader do the ranking.
 */

const LIMIT = 200

export function Transactions() {
  const t = useT()
  const resolveWindow = useWindowResolver()
  const { range, env, refresh, services } = useQueryState()
  const [params, setParams] = useSearchParams()
  const { search } = useLocation()

  const service = params.get('service') ?? ''
  const query = params.get('q') ?? ''
  const level = (params.get('level') ?? '') as TransactionLevel | ''

  const loaded = useResource(
    (signal) => getTransactions({ ...resolveWindow(), ...(service ? { service } : {}), limit: LIMIT }, signal),
    [range.id, env, service],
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

  const all = useMemo(() => [...(loaded.data?.transactions ?? [])].sort(byVerdict), [loaded.data])

  const counts = useMemo(() => {
    const out: Record<TransactionLevel, number> = { critical: 0, warning: 0, normal: 0, unknown: 0 }
    for (const tx of all) out[levelOf(tx)] += 1
    return out
  }, [all])

  const rows = useMemo(() => {
    const needle = query.trim().toLowerCase()
    return all.filter(
      (tx) =>
        (!level || levelOf(tx) === level) &&
        (!needle || tx.name.toLowerCase().includes(needle) || tx.service.toLowerCase().includes(needle)),
    )
  }, [all, query, level])

  // The estate's numbers, summed over the rows rather than averaged across
  // them: a transaction taken a million times weighs a million calls.
  const totals = useMemo(() => {
    let calls = 0
    let errors = 0
    let normal = 0
    let graded = 0
    let rate = 0
    for (const tx of all) {
      calls += tx.calls
      errors += tx.errors
      rate += tx.calls_per_sec
      const segments = txSegments(tx)
      if (segments.length > 0) {
        graded += tx.calls
        normal += segments.find((segment) => segment.state === 'normal')?.count ?? 0
      }
    }
    return { calls, errors, rate, experience: graded > 0 ? normal / graded : null }
  }, [all])

  const serviceNames = useMemo(
    () => (services.data?.services ?? []).map((s) => s.name).sort(),
    [services.data],
  )

  const columns: Column<BusinessTransaction>[] = [
    {
      key: 'name',
      header: t('txs.column.name'),
      compare: (a, b) => TX_LEVEL_RANK[levelOf(a)] - TX_LEVEL_RANK[levelOf(b)] || b.name.localeCompare(a.name),
      render: (tx) => (
        <span className="tx-row-name">
          <StatusDot health={TX_LEVEL_HEALTH[levelOf(tx)]} title={t(`txs.level.${levelOf(tx)}`)} />
          <span className="tx-row-text">
            <span className="cell-name" title={tx.name}>
              {tx.name}
            </span>
            <span className="cell-sub">{tx.service}</span>
          </span>
        </span>
      ),
    },
    {
      key: 'rate',
      header: t('txs.column.rate'),
      numeric: true,
      align: 'right',
      compare: (a, b) => a.calls - b.calls,
      render: (tx) => (
        <>
          {formatRate(tx.calls_per_sec)}
          <Delta now={tx.calls} before={tx.previous?.calls} unit="ratio" polarity="neutral" metric={t('txs.column.rate')} />
        </>
      ),
    },
    {
      key: 'errors',
      header: t('txs.column.errors'),
      numeric: true,
      align: 'right',
      compare: (a, b) => a.error_rate - b.error_rate || a.errors - b.errors,
      render: (tx) => (
        <span className={tx.errors > 0 ? 'cell-bad' : undefined}>
          {formatPercent(tx.error_rate)}
          <Delta
            now={tx.error_rate}
            before={tx.previous?.error_rate}
            unit="points"
            polarity="up-is-bad"
            metric={t('txs.column.errors')}
          />
        </span>
      ),
    },
    {
      key: 'p95',
      header: 'p95',
      numeric: true,
      align: 'right',
      compare: (a, b) => a.latency.p95_ns - b.latency.p95_ns,
      render: (tx) => (
        <>
          {formatDurationNs(tx.latency.p95_ns)}
          <Delta
            now={tx.latency.p95_ns}
            before={tx.previous?.latency.p95_ns}
            unit="ratio"
            polarity="up-is-bad"
            metric="p95"
          />
        </>
      ),
    },
    {
      key: 'baseline',
      header: t('txs.column.baseline'),
      numeric: true,
      align: 'right',
      compare: (a, b) => (a.health?.baseline_ns ?? 0) - (b.health?.baseline_ns ?? 0),
      render: (tx) =>
        tx.health?.baseline_ns ? (
          <span className={tx.health.estimated ? 'tx-estimated' : undefined} title={tx.health.estimated ? t('map.tx.health.estimated') : undefined}>
            {formatDurationNs(tx.health.baseline_ns)}
          </span>
        ) : (
          '—'
        ),
    },
    {
      key: 'experience',
      header: t('txs.column.experience'),
      width: '160px',
      render: (tx) => <TxHealthBar tx={tx} />,
    },
    {
      key: 'tiers',
      header: t('txs.column.tiers'),
      numeric: true,
      align: 'right',
      compare: (a, b) => (a.services?.length ?? 0) - (b.services?.length ?? 0),
      render: (tx) =>
        tx.services === undefined ? (
          <span className="cell-sub">—</span>
        ) : (
          <span title={tx.services.join(' · ')}>{tx.services.length}</span>
        ),
    },
  ]

  return (
    <>
      <PageHeader
        title={t('txs.title')}
        meta={
          <>
            <span>{range.label.toLowerCase()}</span>
            <span>{t('txs.count', { count: all.length })}</span>
          </>
        }
        actions={
          <Link className="button" to={{ pathname: '/map', search }}>
            {t('txs.onMap')}
          </Link>
        }
      />

      <div className="stat-row">
        <Stat label={t('txs.stat.load')} value={formatRate(totals.rate)} hint={t('txs.stat.calls', { count: formatCount(totals.calls) })} />
        <Stat
          label={t('txs.stat.errors')}
          value={formatPercent(totals.calls > 0 ? totals.errors / totals.calls : 0)}
          hint={t('txs.stat.failed', { count: formatCount(totals.errors) })}
        />
        <Stat
          label={t('txs.stat.experience')}
          value={totals.experience === null ? '—' : formatPercent(totals.experience)}
          hint={t('txs.stat.experience.hint')}
        />
        <Stat
          label={t('txs.stat.attention')}
          value={formatCount(counts.critical + counts.warning)}
          hint={t('txs.stat.attention.hint', { critical: counts.critical, warning: counts.warning })}
          tone={counts.critical > 0 ? 'critical' : counts.warning > 0 ? 'warn' : 'ok'}
        />
      </div>

      <Panel flush>
        <div className="tx-toolbar">
          <div className="tx-levels" role="group" aria-label={t('txs.filter.level')}>
            <button
              type="button"
              className={level === '' ? 'tx-level is-active' : 'tx-level'}
              aria-pressed={level === ''}
              onClick={() => setParam('level', '')}
            >
              {t('txs.level.all')} <span className="num">{all.length}</span>
            </button>
            {TX_LEVELS.map((value) => (
              <button
                key={value}
                type="button"
                className={level === value ? 'tx-level is-active' : 'tx-level'}
                aria-pressed={level === value}
                onClick={() => setParam('level', level === value ? '' : value)}
                disabled={counts[value] === 0 && level !== value}
              >
                <StatusDot health={TX_LEVEL_HEALTH[value]} />
                {t(`txs.level.${value}`)} <span className="num">{counts[value]}</span>
              </button>
            ))}
          </div>

          <div className="filter-row">
            <input
              type="search"
              className="tx-search"
              value={query}
              placeholder={t('txs.filter.search')}
              aria-label={t('txs.filter.search')}
              onChange={(event) => setParam('q', event.target.value)}
            />
            <SelectField
              label={t('common.service')}
              value={service}
              onChange={(value) => setParam('service', value)}
              options={[
                { value: '', label: t('txs.filter.anyService') },
                ...serviceNames.map((name) => ({ value: name, label: name })),
              ]}
            />
          </div>
        </div>

        {loaded.loading ? (
          <Spinner label={t('map.tx.loading')} />
        ) : loaded.error ? (
          <ErrorState error={loaded.error} onRetry={loaded.reload} />
        ) : all.length === 0 ? (
          <EmptyState title={t('map.tx.none')} hint={t('map.tx.none.hint')} />
        ) : rows.length === 0 ? (
          <EmptyState title={t('txs.filter.none')} />
        ) : (
          <DataTable
            caption={t('txs.title')}
            columns={columns}
            rows={rows}
            rowKey={txKey}
            rowHref={(tx) => txHref(tx, search)}
            linkLabel={(tx) => `${tx.name} — ${tx.service} — ${t(`txs.level.${levelOf(tx)}`)}`}
            initialSort={{ key: 'name', direction: 'desc' }}
          />
        )}
      </Panel>

      {all.length >= LIMIT && <p className="tx-footnote">{t('txs.limited', { count: LIMIT })}</p>}
    </>
  )
}
