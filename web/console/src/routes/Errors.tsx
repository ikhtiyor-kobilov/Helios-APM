import { useCallback, useMemo } from 'react'
import { Link, useLocation, useSearchParams } from 'react-router'

import { getErrors } from '../lib/api'
import type { ErrorClass } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useAppWindowResolver, useQueryState } from '../state/query'
import { useT } from '../i18n/I18nProvider'
import { ErrorEvidence, ErrorLocation, FailureMessage } from '../analysis/ErrorLocation'
import { causeText, failureHeadline } from '../analysis/failureText'
import { ExceptionsTable } from '../analysis/ExceptionsTable'
import { hasTrace, problemHref } from '../problem/problemLink'
import '../problem/problem.css'
import { DataTable } from '../ui/DataTable'
import type { Column } from '../ui/DataTable'
import { EmptyState, ErrorState, PageHeader, Panel, Pill, Spinner, Stat } from '../ui/primitives'
import { SelectField } from '../ui/Field'
import { NameSearch, matchesName, useNameQuery } from '../ui/NameSearch'
import { Sections } from '../ui/Sections'
import { formatCount, formatRelative } from '../lib/format'
import '../transactions/transactions.css'
import './routes.css'

/*
 * Errors & exceptions: the kinds of failure the selected application (or the
 * estate) had, most frequent first.
 *
 * The service page lists its own dozen; this is every service's, in one
 * table, because during an incident the question is "what is everybody
 * failing with", and the answer is often one exception type thrown in four
 * tiers by the one library they share. Rows are kinds, not occurrences: the
 * exception type and the shape of its message, as the API groups them.
 */

const LIMIT = 500

function key(row: ErrorClass): string {
  return `${row.service}|${row.operation}|${row.type ?? ''}|${row.message ?? ''}`
}

export function Errors() {
  const t = useT()
  const { search } = useLocation()
  const resolveWindow = useAppWindowResolver()
  const { range, env, app, refresh } = useQueryState()
  const [query] = useNameQuery()
  const [params, setParams] = useSearchParams()
  const service = params.get('service') ?? ''
  const setService = useCallback(
    (value: string) =>
      setParams(
        (previous) => {
          const next = new URLSearchParams(previous)
          if (value) next.set('service', value)
          else next.delete('service')
          return next
        },
        { replace: true },
      ),
    [setParams],
  )

  const loaded = useResource((signal) => getErrors({ ...resolveWindow(), limit: LIMIT }, signal), [range.id, env, app], refresh.ms)
  const all = useMemo(() => [...(loaded.data?.errors ?? [])].sort((a, b) => b.occurrences - a.occurrences), [loaded.data])
  // A row that only reports a failure from further down is that failure again,
  // so it is not a kind of failure, and its count is not more failures.
  const causes = useMemo(() => all.filter((row) => !row.caused_by), [all])
  const services = useMemo(() => [...new Set(all.map((row) => row.service))].sort(), [all])
  const matching = useMemo(
    () =>
      all.filter(
        (row) =>
          (!service || row.service === service) && matchesName(query, row.type ?? '', row.message ?? '', row.log_message ?? '', row.operation, row.service),
      ),
    [all, service, query],
  )
  const shown = useMemo(() => matching.filter((row) => !row.caused_by), [matching])
  const symptoms = useMemo(() => matching.filter((row) => row.caused_by), [matching])
  const total = useMemo(() => causes.reduce((sum, row) => sum + row.occurrences, 0), [causes])

  const serviceField = (
    <SelectField
      label={t('common.service')}
      value={service}
      onChange={setService}
      options={[{ value: '', label: t('common.any') }, ...services.map((name) => ({ value: name, label: name }))]}
    />
  )

  const columns: Column<ErrorClass>[] = [
    {
      key: 'type',
      grow: true,
      header: t('errorsPage.column.failure'),
      compare: (a, b) => (a.type || a.operation).localeCompare(b.type || b.operation),
      render: (row) => (
        <span className="tx-row-text">
          {/* A failure with no exception event still has an operation, and
              the row says what it can rather than showing a blank. */}
          <Link className="cell-name" to={problemHref(row, search)}>
            {failureHeadline(t, row)}
          </Link>
          {/* What the service recorded, word for word: the exception's
              message, the span's status or the line its request logged. */}
          <FailureMessage failure={row} className="cell-sub cell-clamp" besides={failureHeadline(t, row)} />
          {row.caused_by && (
            <span className="errors-symptom-cause">
              {/* A deeper span of the same service is not "because of" that
                  service: the row is already its. */}
              {t(row.caused_by.service === row.service ? 'errorsPage.causedBy.same' : 'errorsPage.causedBy', {
                share: Math.round(row.caused_by.share * 100),
                service: row.caused_by.service,
                what: causeText(row.caused_by),
              })}
            </span>
          )}
          <ErrorLocation failure={row} withStack={false} />
          <ErrorEvidence failure={row} />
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
          {/* A logged error's operation is the logger that wrote it. */}
          <span className="cell-sub">{row.source === 'log' ? [t('failure.source.log'), row.operation].filter(Boolean).join(' · ') : row.operation}</span>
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
      render: (row) => formatCount(row.occurrences),
    },
    {
      key: 'first',
      drop: 1,
      header: t('errorsPage.column.first'),
      numeric: true,
      align: 'right',
      compare: (a, b) => Date.parse(a.first_seen) - Date.parse(b.first_seen),
      render: (row) => formatRelative(row.first_seen),
    },
    {
      key: 'last',
      header: t('errorsPage.column.last'),
      numeric: true,
      align: 'right',
      compare: (a, b) => Date.parse(a.last_seen) - Date.parse(b.last_seen),
      render: (row) => formatRelative(row.last_seen),
    },
    {
      key: 'trace',
      header: <span className="sr-only">{t('errors.openTrace')}</span>,
      render: (row) =>
        hasTrace(row) ? (
          <Link to={{ pathname: `/traces/${row.sample_trace}`, search }}>{t('errors.openTrace')}</Link>
        ) : (
          <span className="cell-sub" title={t('errorsPage.noTrace')}>
            —
          </span>
        ),
    },
  ]

  return (
    <>
      <PageHeader
        title={t('errorsPage.title')}
        meta={
          <>
            <span>{range.label.toLowerCase()}</span>
            {env && <Pill>{env}</Pill>}
            {loaded.data && <span>{t('common.shown', { count: shown.length })}</span>}
          </>
        }
        actions={<NameSearch />}
      />

      {loaded.loading && !loaded.data ? (
        <Panel>
          <Spinner label={t('errors.loading')} />
        </Panel>
      ) : loaded.error ? (
        <Panel>
          <ErrorState error={loaded.error} onRetry={loaded.reload} />
        </Panel>
      ) : all.length === 0 ? (
        <Panel>
          <EmptyState title={t('errors.none')} hint={t('errors.none.hint')} />
        </Panel>
      ) : (
        <>
          <div className="stat-row">
            <Stat label={t('errorsPage.stat.kinds')} value={formatCount(causes.length)} hint={t('errorsPage.stat.kinds.hint')} />
            <Stat
              label={t('errorsPage.stat.occurrences')}
              value={formatCount(total)}
              hint={t('errorsPage.stat.occurrences.hint')}
              tone={total > 0 ? 'error' : 'ok'}
            />
            <Stat label={t('errorsPage.stat.services')} value={formatCount(services.length)} hint={t('errorsPage.stat.services.hint')} />
          </div>

          {/* As a classic APM's Errors page: the failures by where they
              happened, and the exceptions by type over every endpoint. */}
          <Sections
            label={t('errorsPage.title')}
            sections={[
              {
                id: 'errors',
                label: t('exceptions.tab.errors'),
                count: shown.length,
                content: (
                  <>
                    <Panel
                      title={t('errorsPage.title')}
                      subtitle={all.length >= LIMIT ? t('txs.truncated', { count: LIMIT }) : t('errors.hint')}
                      actions={serviceField}
                      flush
                    >
                      {shown.length === 0 ? (
                        <EmptyState title={t('errorsPage.filtered.none')} />
                      ) : (
                        <DataTable
                          caption={t('errorsPage.title')}
                          columns={columns}
                          rows={shown}
                          rowKey={key}
                          initialSort={{ key: 'count', direction: 'desc' }}
                          pageSize={50}
                        />
                      )}
                    </Panel>

                    {symptoms.length > 0 && (
                      <Panel title={t('errorsPage.symptoms')} subtitle={t('errorsPage.symptoms.hint')} flush>
                        <DataTable
                          caption={t('errorsPage.symptoms')}
                          columns={columns}
                          rows={symptoms}
                          rowKey={key}
                          initialSort={{ key: 'count', direction: 'desc' }}
                          pageSize={20}
                        />
                      </Panel>
                    )}
                  </>
                ),
              },
              {
                id: 'exceptions',
                label: t('exceptions.title'),
                content: (
                  <Panel title={t('exceptions.title')} subtitle={t('exceptions.hint')} actions={serviceField} flush>
                    <ExceptionsTable service={service} query={query} />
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
