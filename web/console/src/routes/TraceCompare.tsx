import { useEffect, useMemo, useState } from 'react'
import { Link, useSearchParams } from 'react-router'

import { getTrace, getTraces } from '../lib/api'
import type { Trace, TracesResponse } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useI18n } from '../i18n/I18nProvider'
import { buildWaterfall } from '../trace/waterfall'
import { compareTraces, diffKind, pickBaseline } from '../trace/compare'
import type { CallDiff, DiffKind } from '../trace/compare'
import { EmptyState, ErrorState, PageHeader, Panel, Pill, Spinner, Stat } from '../ui/primitives'
import { formatDurationNs, formatPercent, formatDecimal } from '../lib/format'
import './trace.css'

/*
 * "Why was this one slow?" — answered by holding it against one that was not.
 *
 * The page opens on a trace (?a=) and finds its own baseline: the median of
 * the same request's successful traces within six hours of it (?b= once
 * found, so the link someone shares opens on the same pair). Every call path
 * is then ranked by how much of the difference it accounts for, in critical
 * path time, which sums to the whole difference — so the first row is the
 * answer, not a guess at it.
 */

const BASELINE_SPAN_MS = 6 * 60 * 60 * 1000
const SHOWN = 40

export function TraceCompare() {
  const { t } = useI18n()
  const [params, setParams] = useSearchParams()
  const a = params.get('a') ?? ''
  const b = params.get('b') ?? ''
  const [draft, setDraft] = useState('')
  const [all, setAll] = useState(false)

  const slow = useResource<Trace | null>((signal) => (a ? getTrace(a, signal) : Promise.resolve(null)), [a])
  const base = useResource<Trace | null>((signal) => (b ? getTrace(b, signal) : Promise.resolve(null)), [b])

  // With no baseline named, look for the same request's typical run.
  const root = slow.data
  const candidates = useResource<TracesResponse | null>(
    (signal) => {
      if (b || !root) return Promise.resolve(null)
      const at = Date.parse(root.start)
      return getTraces(
        {
          from: new Date(at - BASELINE_SPAN_MS).toISOString(),
          to: new Date(Math.min(at + BASELINE_SPAN_MS, Date.now())).toISOString(),
          service: root.root_service,
          operation: root.root_operation,
          status: 'ok',
          limit: 200,
        },
        signal,
      )
    },
    [b, root?.trace_id],
  )
  const suggested = useMemo(
    () => (candidates.data ? pickBaseline(candidates.data.traces, a) : null),
    [candidates.data, a],
  )
  useEffect(() => {
    if (b || !suggested) return
    setParams(
      (previous) => {
        const next = new URLSearchParams(previous)
        next.set('b', suggested.trace_id)
        // Remembered in the URL, so a reload still says how b was chosen.
        next.set('base', 'median')
        return next
      },
      { replace: true },
    )
  }, [b, suggested, setParams])

  const comparison = useMemo(() => {
    if (!slow.data || !base.data) return null
    return compareTraces(buildWaterfall(slow.data.spans), buildWaterfall(base.data.spans))
  }, [slow.data, base.data])

  const chooseBaseline = (id: string) => {
    const trimmed = id.trim()
    if (!trimmed) return
    setParams((previous) => {
      const next = new URLSearchParams(previous)
      next.set('b', trimmed)
      next.delete('base')
      return next
    })
  }

  const header = (
    <PageHeader
      title={t('compare.title')}
      meta={a ? <span className="mono">{a}</span> : undefined}
      actions={
        a ? (
          <Link className="button" to={`/traces/${encodeURIComponent(a)}`}>
            {t('compare.back')}
          </Link>
        ) : undefined
      }
    />
  )

  if (!a) {
    return (
      <>
        {header}
        <Panel>
          <EmptyState title={t('compare.none.title')} hint={t('compare.none.hint')} />
        </Panel>
      </>
    )
  }

  const picker = (
    <form
      className="compare-pick"
      onSubmit={(event) => {
        event.preventDefault()
        chooseBaseline(draft)
      }}
    >
      <label className="compare-pick-label" htmlFor="compare-b">
        {t('compare.pick')}
      </label>
      <input
        id="compare-b"
        className="mono"
        value={draft}
        placeholder={b || '0af7651916cd43dd8448eb211c80319c'}
        onChange={(event) => setDraft(event.target.value)}
      />
      <button type="submit" className="button">
        {t('compare.pick.go')}
      </button>
    </form>
  )

  if (slow.error || base.error) {
    return (
      <>
        {header}
        <Panel>
          <ErrorState error={(slow.error ?? base.error)!} onRetry={slow.error ? slow.reload : base.reload} />
          {picker}
        </Panel>
      </>
    )
  }

  if (!b && !candidates.loading && !slow.loading && !suggested) {
    return (
      <>
        {header}
        <Panel>
          <EmptyState title={t('compare.noBaseline.title')} hint={t('compare.noBaseline.hint')} />
          {picker}
        </Panel>
      </>
    )
  }

  if (!comparison) {
    return (
      <>
        {header}
        <Panel>
          <Spinner label={t('compare.loading')} />
        </Panel>
      </>
    )
  }

  const changed = comparison.diffs.filter((diff) => diffKind(diff) !== 'same' && diff.deltaNs !== 0)
  const rows = (all ? comparison.diffs : changed).slice(0, SHOWN)
  const lead = changed[0]
  const ratio = comparison.baseNs > 0 ? comparison.slowNs / comparison.baseNs : null
  // The lead call's share is not capped: when it moved more than the whole
  // trace did, the other calls moved the other way, and the sentence says by
  // how much instead of calling 132% "100%".
  const share = lead && comparison.deltaNs !== 0 ? lead.deltaNs / comparison.deltaNs : null
  const restNs = lead ? comparison.deltaNs - lead.deltaNs : 0
  const rest =
    share !== null && (share > 1 || share < 0) && restNs !== 0
      ? t(restNs < 0 ? 'compare.answer.rest.faster' : 'compare.answer.rest.slower', {
          rest: formatDurationNs(Math.abs(restNs)),
          total: `${comparison.deltaNs >= 0 ? '+' : '−'}${formatDurationNs(Math.abs(comparison.deltaNs))}`,
        })
      : null

  return (
    <>
      {header}

      <div className="stat-row">
        <Stat label={t('compare.stat.this')} value={formatDurationNs(comparison.slowNs)} hint={slow.data?.root_operation} />
        <Stat
          label={t('compare.stat.base')}
          value={formatDurationNs(comparison.baseNs)}
          // Only a baseline Helios picked is the median run; one the reader
          // entered is just that trace.
          hint={t(params.get('base') === 'median' ? 'compare.stat.base.hint' : 'compare.stat.base.chosen')}
        />
        <Stat
          label={t('compare.stat.delta')}
          value={`${comparison.deltaNs >= 0 ? '+' : '−'}${formatDurationNs(Math.abs(comparison.deltaNs))}`}
          hint={ratio !== null ? t('compare.stat.ratio', { ratio: formatDecimal(ratio, 1) }) : undefined}
          tone={comparison.deltaNs > 0 ? 'error' : 'ok'}
        />
      </div>

      <Panel title={t('compare.answer')}>
        {lead ? (
          <p className="compare-answer">
            {t(`compare.answer.${diffKind(lead)}`, {
              call: `${lead.service} › ${lead.operation}`,
              delta: formatDurationNs(Math.abs(lead.deltaNs)),
              share: comparison.deltaNs !== 0 ? formatPercent(Math.abs(lead.deltaNs / comparison.deltaNs)) : '—',
              slowCalls: lead.slow?.calls ?? 0,
              baseCalls: lead.base?.calls ?? 0,
            })}
            {rest && <> {rest}</>}
          </p>
        ) : (
          <p className="compare-answer">{t('compare.answer.none')}</p>
        )}
        {picker}
      </Panel>

      <Panel
        title={t('compare.calls')}
        subtitle={t('compare.calls.hint')}
        actions={
          <button type="button" className="button" aria-pressed={all} onClick={() => setAll(!all)}>
            {t('compare.all')}
          </button>
        }
        flush
      >
        <div className="table-scroll">
          <table className="data-table compare-table">
            <thead>
              <tr>
                <th scope="col">{t('compare.col.call')}</th>
                <th scope="col" className="num">{t('compare.col.calls')}</th>
                <th scope="col" className="num">{t('compare.col.this')}</th>
                <th scope="col" className="num">{t('compare.col.base')}</th>
                <th scope="col" className="num">{t('compare.col.delta')}</th>
                <th scope="col">{t('compare.col.what')}</th>
              </tr>
            </thead>
            <tbody>
              {rows.map((diff) => (
                <CompareRow key={diff.path.join('\n')} diff={diff} slowId={a} baseId={b} />
              ))}
            </tbody>
          </table>
        </div>
      </Panel>
    </>
  )
}

const KIND_TONE: Record<DiffKind, string> = {
  'only-slow': 'cell-bad',
  'only-base': 'cell-sub',
  'more-calls': 'cell-bad',
  'fewer-calls': 'cell-sub',
  failed: 'cell-bad',
  slower: 'cell-bad',
  faster: 'cell-ok',
  same: 'cell-sub',
}

function CompareRow({ diff, slowId, baseId }: { diff: CallDiff; slowId: string; baseId: string }) {
  const { t } = useI18n()
  const kind = diffKind(diff)
  // The span opens in the trace that has it: the slow one, unless only the
  // baseline made this call.
  const target = diff.slow
    ? `/traces/${encodeURIComponent(slowId)}?span=${diff.slow.firstSpanId}`
    : `/traces/${encodeURIComponent(baseId)}?span=${diff.base!.firstSpanId}`
  return (
    <tr>
      <td>
        <span className="compare-call" style={{ paddingInlineStart: `${Math.min(diff.depth, 8) * 12}px` }} title={diff.path.join('\n')}>
          <Link className="cell-link" to={target}>
            {diff.service} › {diff.operation}
          </Link>
        </span>
      </td>
      <td className="num">
        {diff.slow?.calls ?? 0} / {diff.base?.calls ?? 0}
      </td>
      <td className="num">{diff.slow ? formatDurationNs(diff.slow.criticalNs) : '—'}</td>
      <td className="num">{diff.base ? formatDurationNs(diff.base.criticalNs) : '—'}</td>
      <td className={`num ${diff.deltaNs > 0 ? 'cell-bad' : diff.deltaNs < 0 ? 'cell-ok' : 'cell-sub'}`}>
        {diff.deltaNs === 0 ? '—' : `${diff.deltaNs > 0 ? '+' : '−'}${formatDurationNs(Math.abs(diff.deltaNs))}`}
      </td>
      <td>
        <Pill>
          <span className={KIND_TONE[kind]}>{t(`compare.kind.${kind}`)}</span>
        </Pill>
      </td>
    </tr>
  )
}
