import { getSystemHealth } from '../../lib/api'
import type { RouteSummary, WorkerStatus } from '../../lib/api'
import { useResource } from '../../hooks/useResource'
import { useQueryState } from '../../state/query'
import { useT } from '../../i18n/I18nProvider'
import { DataTable } from '../../ui/DataTable'
import type { Column } from '../../ui/DataTable'
import { EmptyState, ErrorState, Panel, Spinner, Stat, StatusDot } from '../../ui/primitives'
import { formatBytes, formatCount, formatPercent, formatRelative, formatDecimal } from '../../lib/format'
import { WORKER_HEALTH, diskHealth, poolHealth, streamHealth, streamStale, workerState } from './systemHealth'
import '../../transactions/transactions.css'
import './admin.css'

/*
 * HELIOS's own health: is it ready, are its background loops succeeding, is
 * its collector losing anything, how full is ClickHouse, how busy is the
 * control plane, how fast is the API.
 *
 * Read from one endpoint whose sections fail on their own, so this page still
 * says "ClickHouse could not be read" when ClickHouse is the problem, which is
 * the one moment it matters. The worker and API numbers are this replica's;
 * the page says so, because a standby replica's evaluator that never runs is
 * correct, not broken.
 */

const PIPELINE_COUNTERS = [
  ['helios.pipeline.accepted', 'system.pipeline.accepted'],
  ['helios.pipeline.flushed', 'system.pipeline.flushed'],
  ['helios.pipeline.spilled', 'system.pipeline.spilled'],
  ['helios.pipeline.dropped', 'system.pipeline.dropped'],
  ['helios.pipeline.flush_failures', 'system.pipeline.flushFailures'],
  ['helios.pipeline.lost', 'system.pipeline.lost'],
  ['helios.pipeline.wal_corrupt', 'system.pipeline.walCorrupt'],
] as const

export function System() {
  const t = useT()
  const { refresh } = useQueryState()
  const loaded = useResource((signal) => getSystemHealth(signal), [], refresh.ms || 30_000)
  const data = loaded.data

  if (loaded.loading && !data) return <Spinner label={t('system.loading')} />
  if (loaded.error && !data) return <ErrorState error={loaded.error} onRetry={loaded.reload} />
  if (!data) return null

  const now = Date.parse(data.now)
  const ready = data.ready.every((check) => check.ok)

  const workerColumns: Column<WorkerStatus>[] = [
    {
      key: 'name',
      header: t('system.worker.name'),
      render: (w) => (
        <span className="tx-row-name">
          <StatusDot health={WORKER_HEALTH[workerState(w)]} title={t(`system.worker.state.${workerState(w)}`)} />
          <span className="cell-name">{w.name}</span>
        </span>
      ),
    },
    { key: 'state', header: t('system.worker.state'), render: (w) => t(`system.worker.state.${workerState(w)}`) },
    {
      key: 'success',
      header: t('system.worker.lastSuccess'),
      numeric: true,
      align: 'right',
      render: (w) => (w.last_success ? formatRelative(w.last_success) : '—'),
    },
    { key: 'duration', header: t('system.worker.duration'), numeric: true, align: 'right', render: (w) => (w.runs ? `${w.last_duration_ms.toFixed(0)} ms` : '—') },
    { key: 'runs', header: t('system.worker.runs'), numeric: true, align: 'right', render: (w) => formatCount(w.runs) },
    {
      key: 'failures',
      header: t('system.worker.failures'),
      numeric: true,
      align: 'right',
      render: (w) => <span className={w.failures > 0 ? 'cell-bad' : undefined}>{formatCount(w.failures)}</span>,
    },
    { key: 'error', header: t('system.worker.lastError'), render: (w) => <span className="cell-sub">{w.last_error ?? ''}</span> },
  ]

  const routeColumns: Column<RouteSummary>[] = [
    { key: 'route', header: t('system.api.route'), render: (r) => <code>{r.route}</code> },
    { key: 'count', header: t('system.api.count'), numeric: true, align: 'right', compare: (a, b) => a.count - b.count, render: (r) => formatCount(r.count) },
    {
      key: 'errors',
      header: t('system.api.errors'),
      numeric: true,
      align: 'right',
      compare: (a, b) => a.errors - b.errors,
      render: (r) => <span className={r.errors > 0 ? 'cell-bad' : undefined}>{formatCount(r.errors)}</span>,
    },
    { key: 'mean', header: t('system.api.mean'), numeric: true, align: 'right', compare: (a, b) => a.mean_ms - b.mean_ms, render: (r) => `${formatDecimal(r.mean_ms, 1)} ms` },
    { key: 'max', header: t('system.api.max'), numeric: true, align: 'right', compare: (a, b) => a.max_ms - b.max_ms, render: (r) => `${r.max_ms.toFixed(0)} ms` },
  ]

  return (
    <div className="admin-panel">
      <p className="admin-note">{t('system.note', { version: data.version, since: formatRelative(data.started_at) })}</p>

      <div className="stat-row">
        <Stat
          label={t('system.ready')}
          value={ready ? t('system.ready.yes') : t('system.ready.no')}
          hint={data.ready.map((c) => `${c.name} ${c.ok ? `${c.latency_ms.toFixed(0)} ms` : t('system.ready.down')}`).join(' · ') || t('system.ready.none')}
          tone={ready ? 'ok' : 'critical'}
        />
        <Stat label={t('system.api.streams')} value={formatCount(data.api.active_streams)} hint={t('system.api.streams.hint', { count: data.api.opened_streams })} />
        {data.notifications && (
          <Stat
            label={t('system.notify')}
            value={`${formatCount(data.notifications.failed)} / ${formatCount(data.notifications.recent)}`}
            hint={data.notifications.last_error ? t('system.notify.last', { error: data.notifications.last_error }) : t('system.notify.hint')}
            tone={data.notifications.failed > 0 ? 'warn' : 'ok'}
          />
        )}
      </div>

      <Panel title={t('system.workers')} subtitle={t('system.workers.hint')} flush>
        {(data.workers ?? []).length === 0 ? (
          <EmptyState title={t('system.workers.none')} />
        ) : (
          <DataTable caption={t('system.workers')} columns={workerColumns} rows={data.workers ?? []} rowKey={(w) => w.name} />
        )}
      </Panel>

      <Panel title={t('system.pipeline')} subtitle={t('system.pipeline.hint')} flush>
        {data.storage_error ? (
          <EmptyState title={data.storage_error} />
        ) : !data.storage || (data.storage.pipeline ?? []).length === 0 ? (
          <EmptyState title={t('system.pipeline.none')} hint={t('system.pipeline.none.hint')} />
        ) : (
          <div className="table-scroll">
            <table className="admin-table">
              <caption className="sr-only">{t('system.pipeline')}</caption>
              <thead>
                <tr>
                  <th scope="col">{t('system.pipeline.stream')}</th>
                  {PIPELINE_COUNTERS.map(([, key]) => (
                    <th key={key} scope="col" className="num">
                      {t(key)}
                    </th>
                  ))}
                  <th scope="col" className="num">
                    {t('system.pipeline.wal')}
                  </th>
                  <th scope="col" className="num">
                    {t('system.pipeline.reported')}
                  </th>
                </tr>
              </thead>
              <tbody>
                {(data.storage.pipeline ?? []).map((s) => (
                  <tr key={`${s.instance}|${s.stream}`}>
                    <th scope="row">
                      <span className="tx-row-name">
                        <StatusDot health={streamHealth(s, now)} />
                        <span>
                          {s.stream} <span className="cell-sub">{s.instance}</span>
                        </span>
                      </span>
                    </th>
                    {PIPELINE_COUNTERS.map(([metric, key]) => (
                      <td key={key} className="num">
                        {formatCount(s.values[metric] ?? 0)}
                      </td>
                    ))}
                    <td className="num">{formatBytes(s.values['helios.pipeline.wal_bytes'] ?? 0)}</td>
                    <td className={streamStale(s, now) ? 'num cell-bad' : 'num'}>{formatRelative(s.at)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Panel>

      <div className="app-lower">
        <Panel title={t('system.storage')} subtitle={t('system.storage.hint')}>
          {data.storage_error ? (
            <EmptyState title={data.storage_error} />
          ) : data.storage ? (
            <>
              <div className="stat-row">
                {(data.storage.disks ?? []).map((d) => (
                  <Stat
                    key={d.name}
                    label={t('system.storage.disk', { name: d.name })}
                    value={formatPercent(d.total_bytes ? d.free_bytes / d.total_bytes : 0)}
                    hint={t('system.storage.disk.hint', { free: formatBytes(d.free_bytes), total: formatBytes(d.total_bytes) })}
                    tone={diskHealth(d.free_bytes, d.total_bytes)}
                  />
                ))}
                <Stat label={t('system.storage.parts')} value={formatCount(data.storage.active_parts)} hint={t('system.storage.parts.hint')} />
                <Stat
                  label={t('system.storage.merges')}
                  value={`${formatCount(data.storage.merges)} / ${formatCount(data.storage.mutations)}`}
                  hint={t('system.storage.merges.hint')}
                />
              </div>
              <div className="table-scroll">
                <table className="admin-table">
                  <caption className="sr-only">{t('system.storage.tables')}</caption>
                  <thead>
                    <tr>
                      <th scope="col">{t('system.storage.table')}</th>
                      <th scope="col" className="num">{t('system.storage.rows')}</th>
                      <th scope="col" className="num">{t('system.storage.size')}</th>
                      <th scope="col" className="num">{t('system.storage.parts')}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {(data.storage.tables ?? []).slice(0, 15).map((table) => (
                      <tr key={table.name}>
                        <th scope="row">
                          <code>{table.name}</code>
                        </th>
                        <td className="num">{formatCount(table.rows)}</td>
                        <td className="num">{formatBytes(table.bytes)}</td>
                        <td className="num">{formatCount(table.parts)}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </>
          ) : (
            <EmptyState title={t('system.section.absent')} />
          )}
        </Panel>

        <Panel title={t('system.controlPlane')} subtitle={t('system.controlPlane.hint')}>
          {data.control_plane_error ? (
            <EmptyState title={data.control_plane_error} />
          ) : data.control_plane ? (
            <div className="stat-row">
              <Stat
                label={t('system.controlPlane.pool')}
                value={`${data.control_plane.pool_acquired} / ${data.control_plane.pool_max}`}
                hint={t('system.controlPlane.pool.hint', { idle: data.control_plane.pool_idle, waits: data.control_plane.empty_acquires })}
                tone={poolHealth(data.control_plane)}
              />
              <Stat
                label={t('system.controlPlane.oldest')}
                value={`${data.control_plane.oldest_transaction_seconds.toFixed(0)} s`}
                hint={t('system.controlPlane.oldest.hint')}
              />
              <Stat
                label={t('system.controlPlane.locks')}
                value={formatCount(data.control_plane.waiting_locks)}
                hint={t('system.controlPlane.locks.hint')}
                tone={data.control_plane.waiting_locks > 0 ? 'warn' : 'ok'}
              />
            </div>
          ) : (
            <EmptyState title={t('system.section.absent')} />
          )}
        </Panel>
      </div>

      <Panel title={t('system.api')} subtitle={t('system.api.hint')} flush>
        {(data.api.routes ?? []).length === 0 ? (
          <EmptyState title={t('system.api.none')} />
        ) : (
          <DataTable
            caption={t('system.api')}
            columns={routeColumns}
            rows={data.api.routes ?? []}
            rowKey={(r) => r.route}
            initialSort={{ key: 'mean', direction: 'desc' }}
            pageSize={20}
          />
        )}
      </Panel>
    </div>
  )
}
