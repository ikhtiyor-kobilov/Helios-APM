import { Link, useLocation } from 'react-router'

import { getInfrastructure } from '../lib/api'
import type { Container, Host, TimeRangeJSON } from '../lib/api'
import { hostSeries } from '../charts/buckets'
import { useResource } from '../hooks/useResource'
import { useQueryState, useWindowResolver } from '../state/query'
import { useI18n, useT } from '../i18n/I18nProvider'
import { NameSearch, matchesName, useNameQuery } from '../ui/NameSearch'
import { Sparkline } from '../charts/Sparkline'
import { DataTable } from '../ui/DataTable'
import type { Column } from '../ui/DataTable'
import { EmptyState, ErrorState, PageHeader, Panel, Spinner, Stat, StatusDot } from '../ui/primitives'
import { formatCount, formatPercent, formatRelative } from '../lib/format'
import type { Health } from '../lib/health'
import '../transactions/transactions.css'
import { Sections } from '../ui/Sections'
import './routes.css'

/*
 * The machines and containers under the services.
 *
 * Every other page measures requests. This one measures what the hosts and the
 * container runtime say about themselves, and it exists for the question the
 * request view cannot answer: is checkout slow because of checkout, or because
 * the box it runs on is full? A host past 85% of anything, or a container
 * spending a quarter of its scheduling periods at its CPU quota, is drawn red —
 * the same test the root-cause panel uses, so the two never disagree.
 */

/** Where a utilisation becomes worth a colour. 85% is the investigation's
 *  saturation line; 70% is where it is worth watching. */
function meterHealth(value: number | undefined): Health {
  if (value === undefined || value <= 0) return 'idle'
  if (value >= 0.85) return 'critical'
  if (value >= 0.7) return 'warn'
  return 'ok'
}

/*
 * An image as a reader names it: repository and tag, without the digest.
 *
 * A Swarm service pins its image by digest, so the runtime reports
 * `registry/app:1.4@sha256:` and sixty-four hex characters; that one string
 * was most of the width of the containers table. The digest stays in the
 * cell's title for whoever needs to tell two builds of one tag apart.
 */
function imageLabel(image: string | undefined): string | undefined {
  if (!image) return image
  const at = image.indexOf('@sha256:')
  return at > 0 ? image.slice(0, at) : image
}

function Meter({ value, label }: { value: number | undefined; label: string }) {
  if (value === undefined || value <= 0) return <span className="cell-sub">—</span>
  const health = meterHealth(value)
  return (
    <span className="infra-meter" title={`${label}: ${formatPercent(value)}`}>
      <span className="infra-meter-track" aria-hidden="true">
        <i style={{ width: `${Math.min(value, 1) * 100}%`, background: `var(--${health === 'warn' ? 'warn' : health === 'critical' ? 'crit' : 'ok'})` }} />
      </span>
      <span className="num">{formatPercent(value)}</span>
    </span>
  )
}

export function Infrastructure() {
  const { t, tn } = useI18n()
  const { search } = useLocation()
  const resolveWindow = useWindowResolver()
  const { range, env, refresh } = useQueryState()

  const loaded = useResource(
    (signal) => getInfrastructure({ ...resolveWindow(), step: range.step }, signal),
    [range.id, env],
    refresh.ms,
  )
  const hosts = loaded.data?.hosts ?? []
  const containers = loaded.data?.containers ?? []
  // The name an operator has in mind may be the container's, its image's or
  // the machine's; a host matches by what runs on it as well.
  const [query] = useNameQuery()
  const shownHosts = hosts.filter((host) => matchesName(query, host.name, ...(host.services ?? [])))
  const shownContainers = containers.filter((one) =>
    matchesName(query, one.service, one.name, one.image, one.host),
  )
  const saturatedHosts = hosts.filter((host) => host.saturated).length
  const saturatedContainers = containers.filter((container) => container.saturated).length

  return (
    <>
      <PageHeader
        title={t('infra.title')}
        meta={
          <>
            <span>{range.label.toLowerCase()}</span>
            {loaded.data && <span>{tn('infra.hostCount', hosts.length)}</span>}
            {loaded.data && <span>{tn('infra.containerCount', containers.length)}</span>}
          </>
        }
        actions={hosts.length + containers.length > 0 ? <NameSearch /> : undefined}
      />

      {loaded.loading && !loaded.data ? (
        <Panel>
          <Spinner label={t('infra.loading')} />
        </Panel>
      ) : loaded.error ? (
        <Panel>
          <ErrorState error={loaded.error} onRetry={loaded.reload} />
        </Panel>
      ) : hosts.length === 0 && containers.length === 0 ? (
        <Panel>
          <EmptyState title={t('infra.none')} hint={t('infra.none.hint')} />
        </Panel>
      ) : (
        <>
          <div className="stat-row">
            <Stat label={t('infra.hosts')} value={formatCount(hosts.length)} hint={t('infra.hosts.hint')} />
            <Stat
              label={t('infra.saturated')}
              value={formatCount(saturatedHosts)}
              hint={t('infra.saturated.hint')}
              tone={saturatedHosts > 0 ? 'critical' : 'ok'}
            />
            <Stat label={t('infra.containers')} value={formatCount(containers.length)} hint={t('infra.containers.hint')} />
            <Stat
              label={t('infra.containersSaturated')}
              value={formatCount(saturatedContainers)}
              hint={t('infra.containersSaturated.hint')}
              tone={saturatedContainers > 0 ? 'critical' : 'ok'}
            />
          </div>

          <Sections
            label={t('infra.title')}
            sections={[
              {
                id: 'hosts',
                label: t('infra.hosts'),
                count: shownHosts.length,
                content: (
                  <Panel title={t('infra.hosts')} subtitle={t('infra.hosts.subtitle')} flush>
                    {hosts.length === 0 ? (
                      <EmptyState title={t('infra.hosts.none')} hint={t('infra.hosts.none.hint')} />
                    ) : shownHosts.length === 0 ? (
                      <EmptyState title={t('list.filter.none')} />
                    ) : (
                      <HostTable rows={shownHosts} search={search} grid={loaded.data} />
                    )}
                  </Panel>
                ),
              },
              {
                id: 'containers',
                label: t('infra.containers'),
                count: shownContainers.length,
                content: (
                  <Panel title={t('infra.containers')} subtitle={t('infra.containers.subtitle')} flush>
                    {containers.length === 0 ? (
                      <EmptyState title={t('infra.containers.none')} hint={t('infra.containers.none.hint')} />
                    ) : shownContainers.length === 0 ? (
                      <EmptyState title={t('list.filter.none')} />
                    ) : (
                      <ContainerTable rows={shownContainers} search={search} />
                    )}
                  </Panel>
                ),
              },
            ]}
          />
        </>
      )}
    </>
  )
}

function HostTable({
  rows,
  search,
  grid,
}: {
  rows: Host[]
  search: string
  /** The response's window and step, so a sparkline's quiet minutes are gaps
   *  at their own times rather than squeezed out. */
  grid?: { range: TimeRangeJSON; step_seconds: number } | null
}) {
  const t = useT()
  const seriesOf = (host: Host) =>
    hostSeries(host.series ?? [], grid?.range ?? { from: '', to: '' }, grid?.step_seconds ?? 0)
  const columns: Column<Host>[] = [
    {
      key: 'name',
      header: t('infra.column.host'),
      compare: (a, b) => Number(a.saturated) - Number(b.saturated) || a.name.localeCompare(b.name),
      render: (host) => (
        <span className="tx-row-name">
          <StatusDot health={host.saturated ? 'critical' : meterHealth(Math.max(host.cpu ?? 0, host.memory ?? 0, host.disk ?? 0))} />
          <span className="tx-row-text">
            <span className="cell-name">{host.name}</span>
            {host.last_seen && <span className="cell-sub">{formatRelative(host.last_seen)}</span>}
          </span>
        </span>
      ),
    },
    {
      key: 'cpu',
      header: 'CPU',
      numeric: true,
      compare: (a, b) => (a.cpu ?? 0) - (b.cpu ?? 0),
      render: (host) => (
        <span className="infra-cell">
          <Meter value={host.cpu} label="CPU" />
          <Sparkline values={seriesOf(host).cpu} label={t('infra.cpuOver', { host: host.name })} color="var(--accent-500)" width={90} height={20} />
        </span>
      ),
    },
    {
      key: 'memory',
      header: t('infra.column.memory'),
      numeric: true,
      compare: (a, b) => (a.memory ?? 0) - (b.memory ?? 0),
      render: (host) => (
        <span className="infra-cell">
          <Meter value={host.memory} label={t('infra.column.memory')} />
          <Sparkline values={seriesOf(host).memory} label={t('infra.memoryOver', { host: host.name })} color="var(--secondary-500)" width={90} height={20} />
        </span>
      ),
    },
    {
      key: 'disk',
      header: t('infra.column.disk'),
      numeric: true,
      compare: (a, b) => (a.disk ?? 0) - (b.disk ?? 0),
      render: (host) => <Meter value={host.disk} label={t('infra.column.disk')} />,
    },
    {
      key: 'services',
      header: t('infra.column.services'),
      grow: true,
      render: (host) =>
        (host.services ?? []).length === 0 ? (
          <span className="cell-sub">—</span>
        ) : (
          <span className="cell-tags">
            {host.services!.slice(0, 6).map((service) => (
              <Link key={service} className="cell-link" to={{ pathname: `/services/${encodeURIComponent(service)}`, search }}>
                {service}
              </Link>
            ))}
            {host.services!.length > 6 && <span className="cell-sub">+{host.services!.length - 6}</span>}
          </span>
        ),
    },
  ]
  return (
    <DataTable
      caption={t('infra.hosts')}
      columns={columns}
      rows={rows}
      rowKey={(host) => host.name}
      initialSort={{ key: 'name', direction: 'desc' }}
    />
  )
}

function ContainerTable({ rows, search }: { rows: Container[]; search: string }) {
  const t = useT()
  const columns: Column<Container>[] = [
    {
      key: 'service',
      header: t('infra.column.container'),
      grow: true,
      compare: (a, b) => Number(a.saturated) - Number(b.saturated) || a.service.localeCompare(b.service),
      render: (container) => (
        <span className="tx-row-name">
          <StatusDot health={container.saturated ? 'critical' : meterHealth(Math.max(container.cpu ?? 0, container.memory ?? 0))} />
          <span className="tx-row-text">
            <Link className="cell-link" to={{ pathname: `/services/${encodeURIComponent(container.service)}`, search }}>
              {container.service}
            </Link>
            <span className="cell-sub" title={[container.name, container.image].filter(Boolean).join(' · ')}>
              {[container.name, imageLabel(container.image)].filter(Boolean).join(' · ') || '—'}
            </span>
          </span>
        </span>
      ),
    },
    {
      key: 'host',
      header: t('infra.column.host'),
      compare: (a, b) => (a.host ?? '').localeCompare(b.host ?? ''),
      render: (container) => container.host || <span className="cell-sub">—</span>,
    },
    {
      key: 'cpu',
      header: t('infra.column.cpuLimit'),
      numeric: true,
      compare: (a, b) => (a.cpu ?? 0) - (b.cpu ?? 0),
      render: (container) => <Meter value={container.cpu} label="CPU" />,
    },
    {
      key: 'memory',
      header: t('infra.column.memory'),
      numeric: true,
      compare: (a, b) => (a.memory ?? 0) - (b.memory ?? 0),
      render: (container) => <Meter value={container.memory} label={t('infra.column.memory')} />,
    },
    {
      key: 'throttled',
      header: t('infra.column.throttled'),
      numeric: true,
      align: 'right',
      compare: (a, b) => (a.cpu_throttled ?? 0) - (b.cpu_throttled ?? 0),
      render: (container) =>
        container.cpu_throttled ? (
          <span className={container.cpu_throttled >= 0.25 ? 'cell-bad' : undefined} title={t('infra.throttled.hint')}>
            {formatPercent(container.cpu_throttled)}
          </span>
        ) : (
          <span className="cell-sub">—</span>
        ),
    },
  ]
  return (
    <DataTable
      caption={t('infra.containers')}
      columns={columns}
      rows={rows}
      rowKey={(container) => container.service}
      initialSort={{ key: 'service', direction: 'desc' }}
    />
  )
}
