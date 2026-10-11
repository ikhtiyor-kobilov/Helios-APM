import { Link, useLocation } from 'react-router'

import { getTransactionDetail } from '../lib/api'
import type { TransactionHotspot, TransactionSnapshot } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useWindowResolver } from '../state/query'
import { useT } from '../i18n/I18nProvider'
import { EmptyState, Spinner } from '../ui/primitives'
import { formatClock, formatCount, formatDurationNs, formatPercent } from '../lib/format'
import { txHref } from '../transactions/status'

/*
 * Where a transaction's time actually goes, and which of its traces to open.
 *
 * The table above says a checkout takes 4 seconds. This says which 4 seconds:
 * 400ms in the entry point, 2.1s waiting on a database called forty times, a
 * second in a service nobody suspected. That breakdown is the difference
 * between knowing a transaction is slow and knowing what to do on Monday.
 *
 * The time is exclusive — a span's own duration minus its children's — because
 * inclusive time ranks the entry point first every time. A checkout's root
 * span is by definition as slow as the checkout, and a list topped by it
 * answers nothing.
 *
 * Both halves are computed over a sample of the transaction's traces, and the
 * panel says how large it was. The alternative is reading every span of every
 * checkout in the window, which is the one unbounded query a console page
 * could make.
 */

interface Props {
  /** The selected transaction as `service|name`, or null when none is. */
  selected: string | null
  refreshMs: number
}

export function splitTransactionKey(key: string): { service: string; name: string } | null {
  // Only the first separator: a transaction name can contain anything, and
  // splitting on all of them would truncate one that has a pipe in it.
  const at = key.indexOf('|')
  if (at <= 0 || at === key.length - 1) return null
  return { service: key.slice(0, at), name: key.slice(at + 1) }
}

export function MapTransactionDetail({ selected, refreshMs }: Props) {
  const t = useT()
  const { search } = useLocation()
  const resolveWindow = useWindowResolver()
  const chosen = selected ? splitTransactionKey(selected) : null

  const loaded = useResource(
    (signal) =>
      chosen
        ? getTransactionDetail({ ...resolveWindow(), ...chosen }, signal)
        : Promise.resolve(null),
    [resolveWindow, chosen?.service, chosen?.name],
    refreshMs,
  )

  if (!chosen) return null

  const detail = loaded.data
  return (
    <section className="map-txdetail" aria-labelledby="map-txdetail-title">
      <header>
        <h3 id="map-txdetail-title" className="map-section-title">
          {chosen.name}
        </h3>
        <p className="map-section-hint">
          {detail
            ? t('map.txdetail.sampled', { count: formatCount(detail.sampled) })
            : t('map.txdetail.hint')}
        </p>
        {/* The map shows where it goes; its own page shows everything else. The
            selection and highlight parameters stay behind on the map. */}
        <Link className="cell-link" to={txHref(chosen, withoutMapParams(search))}>
          {t('map.txdetail.open')}
        </Link>
      </header>

      {loaded.loading && !detail ? (
        <Spinner label={t('map.txdetail.loading')} />
      ) : !detail || detail.sampled === 0 ? (
        <EmptyState title={t('map.txdetail.none')} hint={t('map.txdetail.none.hint')} />
      ) : (
        <>
          <h4 className="map-txdetail-heading">{t('map.txdetail.hotspots')}</h4>
          <ol className="map-txdetail-hotspots">
            {detail.hotspots.map((hotspot) => (
              <Hotspot key={`${hotspot.service}|${hotspot.operation}|${hotspot.kind}`} hotspot={hotspot} />
            ))}
          </ol>

          <h4 className="map-txdetail-heading">{t('map.txdetail.snapshots')}</h4>
          {detail.snapshots.length === 0 ? (
            <p className="map-section-hint">{t('map.txdetail.snapshots.none')}</p>
          ) : (
            <ul className="map-txdetail-snapshots">
              {detail.snapshots.map((snapshot) => (
                <Snapshot key={snapshot.trace_id} snapshot={snapshot} />
              ))}
            </ul>
          )}
        </>
      )}
    </section>
  )
}

function Hotspot({ hotspot }: { hotspot: TransactionHotspot }) {
  const t = useT()

  // What it was waiting on, where the telemetry said so. A row that reads
  // `postgresql` rather than `orders-db` is a peer.service nobody set, and the
  // setup page says so.
  const where = hotspot.backend || hotspot.service

  return (
    <li className="map-txdetail-hotspot">
      <span className="map-txdetail-bar" aria-hidden="true">
        <i style={{ width: `${Math.max(hotspot.share * 100, 1)}%` }} />
      </span>
      <span className="map-txdetail-what">
        <span className="map-txdetail-op" title={hotspot.operation}>
          {hotspot.operation}
        </span>
        <span className="map-txdetail-where">{where}</span>
      </span>
      <span className="num map-txdetail-time">
        {formatDurationNs(hotspot.avg_ns)}
        <span className="map-txdetail-share">{formatPercent(hotspot.share)}</span>
      </span>
      <span className="num map-txdetail-count">
        {/* Per transaction rather than in total: forty database calls per
            checkout is a loop, and the total only says the service is busy. */}
        {t('map.txdetail.perTransaction', { count: hotspot.per_transaction.toFixed(1) })}
        {hotspot.errors > 0 && (
          <span className="cell-bad">
            {t('map.txdetail.errors', { count: formatCount(hotspot.errors) })}
          </span>
        )}
      </span>
    </li>
  )
}

function Snapshot({ snapshot }: { snapshot: TransactionSnapshot }) {
  const t = useT()
  return (
    <li className="map-txdetail-snapshot">
      <Link to={`/traces/${snapshot.trace_id}`}>
        <span className={snapshot.reason === 'failed' ? 'cell-bad' : ''}>
          {t(`map.txdetail.reason.${snapshot.reason}`)}
        </span>
        <span className="num">{formatDurationNs(snapshot.duration_ns)}</span>
        <span className="map-txdetail-when">{formatClock(snapshot.start)}</span>
      </Link>
    </li>
  )
}

function withoutMapParams(search: string): string {
  const params = new URLSearchParams(search)
  for (const key of ['tx', 'txsort', 'service', 'q', 'unhealthy', 'colour', 'series']) params.delete(key)
  return params.toString()
}
