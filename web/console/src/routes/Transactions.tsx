import { UnroutedNote } from '../transactions/UnroutedNote'
import { useRetiredSending } from '../hooks/useAppMembers'
import { RetiredNote, retiredNames } from './RetiredNote'
import { useCallback, useMemo } from 'react'
import { useLocation, useSearchParams } from 'react-router'

import { getTransactions } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useAppWindowResolver, useQueryState } from '../state/query'
import { useT } from '../i18n/I18nProvider'
import { EmptyState, ErrorState, PageHeader, Panel, Pill, Spinner, Stat } from '../ui/primitives'
import { SelectField } from '../ui/Field'
import { NameSearch, useNameQuery } from '../ui/NameSearch'
import { formatCount } from '../lib/format'
import { TransactionTable } from '../transactions/TransactionTable'
import { TX_PROBLEMS, filterTransactions, methodsOf } from '../transactions/filter'
import { byVerdict } from '../transactions/status'
import '../transactions/transactions.css'
import './routes.css'

/*
 * Business transactions: every entry point the selected application (or the
 * estate) answers, worst first.
 *
 * The same rows the application overview lists under its map, but all of them
 * and with the filters an incident asks for — which ones fail, which ones are
 * slower than they normally are, which ones got worse than the window before.
 * Every filter is in the URL beside the window, so a narrowed list is a link.
 */

// One read is the list: the rollup is per transaction, not per call, and an
// estate with more entry points than this is told so rather than cut silently.
const LIMIT = 500

export function Transactions() {
  const t = useT()
  const { search } = useLocation()
  const resolveWindow = useAppWindowResolver()
  const { range, env, app, refresh } = useQueryState()
  const [query] = useNameQuery()
  const retired = useRetiredSending()
  const [params, setParams] = useSearchParams()
  const problem = params.get('problem') ?? ''
  const entry = params.get('entry') ?? ''
  const method = params.get('method') ?? ''

  const setParam = useCallback(
    (key: string, value: string) =>
      setParams(
        (previous) => {
          const next = new URLSearchParams(previous)
          if (value) next.set(key, value)
          else next.delete(key)
          return next
        },
        { replace: true },
      ),
    [setParams],
  )

  const loaded = useResource(
    (signal) => getTransactions({ ...resolveWindow(), limit: LIMIT }, signal),
    [range.id, env, app],
    refresh.ms,
  )
  const all = useMemo(() => [...(loaded.data?.transactions ?? [])].sort(byVerdict), [loaded.data])
  const entries = useMemo(() => [...new Set(all.map((tx) => tx.service))].sort(), [all])
  const methods = useMemo(() => methodsOf(all), [all])
  const counts = useMemo(
    () => Object.fromEntries(TX_PROBLEMS.map((p) => [p, filterTransactions(all, { problem: p }).length])),
    [all],
  )
  const shown = useMemo(() => filterTransactions(all, { query, problem, entry, method }), [all, query, problem, entry, method])

  return (
    <>
      <PageHeader
        title={t('txs.title')}
        meta={
          <>
            <span>{range.label.toLowerCase()}</span>
            {env && <Pill>{env}</Pill>}
            {loaded.data && <span>{t('common.shown', { count: shown.length })}</span>}
          </>
        }
      />

      <RetiredNote
        retired={retired.retired}
        onRestored={() => {
          retired.reload()
          loaded.reload()
        }}
      />
      <UnroutedNote rows={all} />

      {loaded.loading && !loaded.data ? (
        <Panel>
          <Spinner label={t('txs.loading')} />
        </Panel>
      ) : loaded.error ? (
        <Panel>
          <ErrorState error={loaded.error} onRetry={loaded.reload} />
        </Panel>
      ) : all.length === 0 ? (
        <Panel>
          {/* The general line would say nothing starts here, while a retired
              entry point is starting them and only this list leaves it out. */}
          {retired.retired.length > 0 ? (
            <EmptyState title={t('retired.empty', { services: retiredNames(retired.retired) })} hint={t('retired.empty.hint')} />
          ) : (
            <EmptyState title={t('apps.transactions.none')} hint={t('apps.transactions.none.hint')} />
          )}
        </Panel>
      ) : (
        <>
          <div className="stat-row">
            <Stat label={t('txs.stat.total')} value={formatCount(all.length)} hint={t('txs.stat.total.hint')} />
            <Stat
              label={t('txs.problem.failed')}
              value={formatCount(counts.failed ?? 0)}
              hint={t('txs.problem.failed.hint')}
              tone={counts.failed ? 'error' : 'ok'}
            />
            <Stat
              label={t('txs.problem.slow')}
              value={formatCount(counts.slow ?? 0)}
              hint={t('txs.problem.slow.hint')}
              tone={counts.slow ? 'warn' : 'ok'}
            />
            <Stat
              label={t('txs.problem.regressed')}
              value={formatCount(counts.regressed ?? 0)}
              hint={t('txs.problem.regressed.hint')}
              tone={counts.regressed ? 'warn' : 'ok'}
            />
          </div>

          <Panel title={t('common.filters')}>
            <div className="filter-row">
              <NameSearch />
              <SelectField
                label={t('txs.filter.problem')}
                value={problem}
                onChange={(value) => setParam('problem', value)}
                options={[
                  { value: '', label: t('common.any') },
                  ...TX_PROBLEMS.map((p) => ({ value: p, label: t(`txs.problem.${p}`) })),
                ]}
              />
              <SelectField
                label={t('txs.filter.entry')}
                value={entry}
                onChange={(value) => setParam('entry', value)}
                options={[{ value: '', label: t('common.any') }, ...entries.map((name) => ({ value: name, label: name }))]}
              />
              {methods.length > 0 && (
                <SelectField
                  label={t('txs.filter.method')}
                  value={method}
                  onChange={(value) => setParam('method', value)}
                  options={[{ value: '', label: t('common.any') }, ...methods.map((m) => ({ value: m, label: m }))]}
                />
              )}
            </div>
          </Panel>

          <Panel
            title={t('txs.title')}
            subtitle={all.length >= LIMIT ? t('txs.truncated', { count: LIMIT }) : t('apps.transactions.hint')}
            flush
          >
            {shown.length === 0 ? (
              <EmptyState title={t('txs.filtered.none')} />
            ) : (
              <TransactionTable rows={shown} search={search} pageSize={50} />
            )}
          </Panel>
        </>
      )}
    </>
  )
}
