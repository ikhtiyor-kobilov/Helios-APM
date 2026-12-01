import { useMemo } from 'react'
import { Link, useLocation } from 'react-router'

import { getExceptions } from '../lib/api'
import type { ExceptionGroup } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useAppWindowResolver, useQueryState } from '../state/query'
import { useT } from '../i18n/I18nProvider'
import { DataTable } from '../ui/DataTable'
import type { Column } from '../ui/DataTable'
import { EmptyState, ErrorState, Spinner } from '../ui/primitives'
import { matchesName } from '../ui/NameSearch'
import { formatCount, formatDecimal, formatRelative } from '../lib/format'

/*
 * The errors page's Exceptions view, as a classic APM's Exceptions tab: one row
 * per kind of exception and the service it was thrown in, summed over every
 * endpoint and message, with its rate. The list beside it answers "what is
 * failing where"; this answers "which exception is the noisiest", which that
 * list splits into one row per endpoint and message shape.
 *
 * A row's name is what the service recorded: the exception type, the HTTP
 * status of a failure that recorded nothing else, or the logger of an ERROR
 * line with no exception type. Its link opens the list filtered to it.
 */

const LIMIT = 100

function key(row: ExceptionGroup): string {
  return `${row.service}|${row.type ?? ''}|${row.logger ?? ''}`
}

export function ExceptionsTable({ service, query }: { service: string; query: string }) {
  const t = useT()
  const { search } = useLocation()
  const resolveWindow = useAppWindowResolver()
  const { range, env, app, refresh } = useQueryState()
  const loaded = useResource((signal) => getExceptions({ ...resolveWindow(), limit: LIMIT }, signal), [range.id, env, app], refresh.ms)
  const rows = useMemo(
    () =>
      (loaded.data?.exceptions ?? []).filter(
        (row) => (!service || row.service === service) && matchesName(query, row.type ?? '', row.logger ?? '', row.sample_message ?? '', row.service),
      ),
    [loaded.data, service, query],
  )

  const name = (row: ExceptionGroup) =>
    row.type || (row.logger ? `${t('failure.source.log')} · ${row.logger}` : row.source === 'log' ? t('failure.source.log') : t('exceptions.untyped'))

  // The list, filtered to this row: its service and its name.
  const listed = (row: ExceptionGroup) => {
    const next = new URLSearchParams(search)
    next.delete('tab')
    next.set('service', row.service)
    const q = row.type || row.logger
    if (q) next.set('q', q)
    else next.delete('q')
    return `/errors?${next.toString()}`
  }

  const columns: Column<ExceptionGroup>[] = [
    {
      key: 'type',
      grow: true,
      header: t('exceptions.column.type'),
      compare: (a, b) => name(a).localeCompare(name(b)),
      render: (row) => (
        <span className="tx-row-text">
          <Link className="cell-name" to={listed(row)}>
            {name(row)}
          </Link>
          {row.sample_message && (
            <span className="cell-sub cell-clamp" title={row.sample_message}>
              {row.sample_message}
            </span>
          )}
        </span>
      ),
    },
    {
      key: 'service',
      header: t('common.service'),
      compare: (a, b) => a.service.localeCompare(b.service),
      render: (row) => (
        <span className="tx-row-text">
          <Link to={{ pathname: `/services/${encodeURIComponent(row.service)}`, search }}>{row.service}</Link>
          {/* A logged error's "operations" are the loggers that wrote it. */}
          <span className="cell-sub">
            {t(row.source === 'log' || row.logger ? 'exceptions.loggers' : 'exceptions.operations', { count: formatCount(row.operations) })}
          </span>
        </span>
      ),
    },
    {
      key: 'count',
      header: t('errorsPage.column.count'),
      numeric: true,
      align: 'right',
      compare: (a, b) => a.occurrences - b.occurrences,
      magnitude: (row) => row.occurrences,
      magnitudeColor: () => 'var(--error)',
      render: (row) => (
        <span className="tx-row-text">
          {formatCount(row.occurrences)}
          {/* Listed as a classic APM lists an ignored exception: a rule said it
              is not an error, so it is not counted against an endpoint. */}
          {(row.ignored ?? 0) > 0 && <span className="cell-sub">{t('exceptions.ignored', { count: formatCount(row.ignored ?? 0) })}</span>}
        </span>
      ),
    },
    {
      key: 'rate',
      header: t('exceptions.column.perMinute'),
      numeric: true,
      align: 'right',
      compare: (a, b) => a.per_minute - b.per_minute,
      render: (row) => formatDecimal(row.per_minute, row.per_minute < 10 ? 2 : 0),
    },
    {
      key: 'last',
      header: t('errorsPage.column.last'),
      numeric: true,
      align: 'right',
      compare: (a, b) => Date.parse(a.last_seen) - Date.parse(b.last_seen),
      render: (row) => formatRelative(row.last_seen),
    },
  ]

  if (loaded.loading && !loaded.data) return <Spinner label={t('errors.loading')} />
  if (loaded.error) return <ErrorState error={loaded.error} onRetry={loaded.reload} />
  if (rows.length === 0) return <EmptyState title={t('errorsPage.filtered.none')} />
  return (
    <DataTable
      caption={t('exceptions.title')}
      columns={columns}
      rows={rows}
      rowKey={key}
      initialSort={{ key: 'count', direction: 'desc' }}
      pageSize={50}
    />
  )
}
