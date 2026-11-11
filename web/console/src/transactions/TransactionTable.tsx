import { useT } from '../i18n/I18nProvider'
import type { BusinessTransaction } from '../lib/api'
import { DataTable } from '../ui/DataTable'
import type { Column } from '../ui/DataTable'
import { Delta } from '../ui/Delta'
import { StatusDot } from '../ui/primitives'
import { formatDurationNs, formatPercent, formatRate } from '../lib/format'
import { TxHealthBar } from './TxHealthBar'
import { TX_LEVEL_HEALTH, TX_LEVEL_RANK, levelOf, txHref, txKey } from './status'
import './transactions.css'

/*
 * The business transaction table: the list page's body, and an
 * application's transactions on its own page. One component so a transaction
 * reads the same wherever it is listed.
 *
 * Sorted by verdict by default, worst first, then by name.
 */
export function TransactionTable({
  rows,
  search,
  traced,
  onTrace,
  pageSize,
}: {
  rows: BusinessTransaction[]
  search: string
  /** The transaction whose path the map beside the table holds up. */
  traced?: string | null
  /** Given, each row can hold its path up on the map. */
  onTrace?: (tx: BusinessTransaction | null) => void
  /** Rows per page; unpaged when absent, as an overview's short list is. */
  pageSize?: number
}) {
  const t = useT()

  const columns: Column<BusinessTransaction>[] = [
    {
      key: 'name',
      grow: true,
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
      magnitude: (tx) => tx.calls,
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
      drop: 2,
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
      drop: 1,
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

  if (onTrace) {
    columns.push({
      key: 'trace',
      header: <span className="sr-only">{t('apps.tx.onMap')}</span>,
      render: (tx) => {
        const on = traced === txKey(tx)
        return (
          <button
            type="button"
            className="button tx-trace"
            aria-pressed={on}
            title={t('apps.tx.onMap.hint')}
            onClick={(event) => {
              // The row is a link; this button is not the way into it.
              event.stopPropagation()
              onTrace(on ? null : tx)
            }}
          >
            {t('apps.tx.onMap')}
          </button>
        )
      },
    })
  }

  return (
    <DataTable
      caption={t('txs.title')}
      columns={columns}
      rows={rows}
      rowKey={txKey}
      rowHref={(tx) => txHref(tx, search)}
      linkLabel={(tx) => `${tx.name} — ${tx.service} — ${t(`txs.level.${levelOf(tx)}`)}`}
      initialSort={{ key: 'name', direction: 'desc' }}
      {...(pageSize ? { pageSize } : {})}
    />
  )
}
