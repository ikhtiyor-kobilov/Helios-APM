import { getTransactionMethods } from '../lib/api'
import type { SlowMethod } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useQueryState, useWindowResolver } from '../state/query'
import { useT } from '../i18n/I18nProvider'
import { DataTable } from '../ui/DataTable'
import type { Column } from '../ui/DataTable'
import { EmptyState, ErrorState, Panel, Spinner } from '../ui/primitives'
import { formatCount, formatDurationNs, formatPercent } from '../lib/format'

/*
 * The code that is slow across this transaction's slowest traces.
 *
 * Only code: profiler-made spans and internal spans. A database statement and
 * an outbound call have pages of their own; a method has nowhere else to be
 * seen. A row opens the trace where that method had the most time of its own,
 * on its call tree.
 */

export function SlowMethods({ service, name }: { service: string; name: string }) {
  const t = useT()
  const resolveWindow = useWindowResolver()
  const { range, env } = useQueryState()
  const methods = useResource(
    (signal) => getTransactionMethods({ ...resolveWindow(), service, name }, signal),
    [range.id, env, service, name],
  )

  const columns: Column<SlowMethod>[] = [
    {
      key: 'name',
      header: t('txv.methods.method'),
      render: (row) => (
        <span className="cell-service" title={row.code}>
          <span className="cell-name">{row.name}</span>
          <span className="cell-sub">
            {row.service}
            {row.inferred && ` · ${t('callgraph.inferred')}`}
          </span>
        </span>
      ),
    },
    {
      key: 'traces',
      header: t('txv.methods.traces'),
      numeric: true,
      align: 'right',
      compare: (a, b) => a.traces - b.traces,
      render: (row) => formatPercent(row.trace_share),
    },
    {
      key: 'avg',
      header: t('txv.methods.avg'),
      numeric: true,
      align: 'right',
      compare: (a, b) => a.avg_self_ns - b.avg_self_ns,
      render: (row) => `${row.inferred ? '≈' : ''}${formatDurationNs(row.avg_self_ns)}`,
    },
    {
      key: 'share',
      header: t('txv.methods.share'),
      numeric: true,
      align: 'right',
      compare: (a, b) => a.self_share - b.self_share,
      magnitude: (row) => row.self_share,
      render: (row) => formatPercent(row.self_share),
    },
  ]

  const data = methods.data
  return (
    <Panel
      title={t('txv.methods')}
      subtitle={data ? t('txv.methods.sampled', { count: formatCount(data.sampled) }) : t('txv.methods.hint')}
      flush
    >
      {methods.error ? (
        <ErrorState error={methods.error} onRetry={methods.reload} />
      ) : !data ? (
        <Spinner label={t('txv.methods.loading')} />
      ) : data.methods.length === 0 ? (
        <EmptyState title={t('txv.methods.none')} hint={data.inferred ? undefined : t('callgraph.blind')} />
      ) : (
        <>
          <DataTable
            caption={t('txv.methods')}
            columns={columns}
            rows={data.methods}
            rowKey={(row) => `${row.service}|${row.name}|${row.kind}`}
            initialSort={{ key: 'share', direction: 'desc' }}
            rowHref={(row) => `/traces/${row.worst_trace_id}?view=callgraph&span=${row.worst_span_id}`}
            linkLabel={(row) => t('txv.methods.open', { method: row.name })}
          />
          {data.skipped > 0 && <p className="section-hint">{t('txv.methods.skipped', { count: data.skipped })}</p>}
          {!data.inferred && <p className="section-hint">{t('callgraph.blind')}</p>}
        </>
      )}
    </Panel>
  )
}
