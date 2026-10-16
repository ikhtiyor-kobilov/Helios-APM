import { useEffect, useState } from 'react'
import type { KeyboardEvent } from 'react'
import { Link, useSearchParams } from 'react-router'

import { ApiError, runAnalytics } from '../lib/api'
import type { AnalyticsResult } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useQueryState, useWindowResolver } from '../state/query'
import { useT } from '../i18n/I18nProvider'
import { formatCount } from '../lib/format'
import { EmptyState, ErrorState, PageHeader, Panel, Spinner } from '../ui/primitives'
import '../ui/DataTable.css'
import './analytics.css'

/*
 * The analytics query language: the one question no page asks.
 *
 * Every other page is a fixed question; this one takes a query over the
 * window's transactions — SQL-shaped, a closed list of fields and functions —
 * and answers with a table. The query is in the URL (`query=`), so a question
 * pasted into an incident channel opens already answered, and running is an
 * explicit act (the button, or Ctrl+Enter) rather than every keystroke: a
 * half-typed query is not a question, and each run scans spans.
 *
 * When a query does not parse, the API says where, and the page marks that
 * spot in the text instead of leaving the reader to count characters.
 */

const EXAMPLES = [
  'SELECT transaction, count(*), p95(duration)\nGROUP BY transaction\nORDER BY p95(duration) DESC\nLIMIT 20',
  "SELECT service, count(*)\nWHERE status = 'error'\nGROUP BY service",
  "SELECT *\nWHERE duration > 1000\nLIMIT 50",
  "SELECT attributes['customer.tier'], uniq(user), avg(duration)\nGROUP BY attributes['customer.tier']",
]

export function Analytics() {
  const t = useT()
  const [params, setParams] = useSearchParams()
  const resolveWindow = useWindowResolver()
  const { range, env } = useQueryState()
  const asked = params.get('query') ?? ''
  const [draft, setDraft] = useState(asked || EXAMPLES[0]!)

  // Back and forward move between questions; the box follows the URL.
  useEffect(() => {
    if (asked) setDraft(asked)
  }, [asked])

  const answer = useResource(
    (signal) => (asked ? runAnalytics(asked, resolveWindow(), signal) : Promise.resolve(null)),
    [asked, range.id, env],
  )

  const run = () => {
    const text = draft.trim()
    if (!text) return
    if (text === asked) {
      answer.reload()
      return
    }
    setParams((previous) => {
      const next = new URLSearchParams(previous)
      next.set('query', text)
      return next
    })
  }

  const onKey = (event: KeyboardEvent<HTMLTextAreaElement>) => {
    if (event.key === 'Enter' && (event.ctrlKey || event.metaKey)) {
      event.preventDefault()
      run()
    }
  }

  const failure = answer.error instanceof ApiError && answer.error.code === 'invalid_query' ? answer.error : null

  return (
    <>
      <PageHeader
        title={t('analytics.title')}
        meta={<span>{range.label.toLowerCase()}</span>}
      />

      <Panel>
        <div className="an-editor">
          <textarea
            className="an-query"
            spellCheck={false}
            rows={5}
            value={draft}
            aria-label={t('analytics.query')}
            onChange={(event) => setDraft(event.target.value)}
            onKeyDown={onKey}
          />
          <div className="an-actions">
            <span className="cell-sub">{t('analytics.hint')}</span>
            <button type="button" className="button button-primary" onClick={run} disabled={!draft.trim()}>
              {t('analytics.run')}
            </button>
          </div>
          <details className="an-reference">
            <summary>{t('analytics.reference')}</summary>
            <dl>
              <dt>{t('analytics.reference.fields')}</dt>
              <dd>
                <code>service, transaction, env, status, method, user, version, instance, trace_id, timestamp</code>{' '}
                {t('analytics.reference.text')}; <code>duration</code> (ms), <code>http_status</code>{' '}
                {t('analytics.reference.number')}; <code>attributes['key']</code>
              </dd>
              <dt>{t('analytics.reference.functions')}</dt>
              <dd>
                <code>count(*), uniq(f), avg, min, max, sum, p50, p90, p95, p99</code>
              </dd>
              <dt>{t('analytics.reference.conditions')}</dt>
              <dd>
                <code>= != &lt; &lt;= &gt; &gt;= IN (…) LIKE 'a*' AND OR NOT ( )</code>
              </dd>
            </dl>
          </details>
          <div className="an-examples" role="group" aria-label={t('analytics.examples')}>
            {EXAMPLES.map((example) => (
              <button key={example} type="button" className="button" onClick={() => setDraft(example)}>
                <code>{example.split('\n')[0]}</code>
              </button>
            ))}
          </div>
        </div>
      </Panel>

      {!asked ? null : failure ? (
        <Panel>
          <div className="an-error" role="alert">
            <p className="state-title">{failure.message}</p>
            <pre className="an-error-text">
              <Marked text={asked} pos={failure.pos ?? 0} />
            </pre>
          </div>
        </Panel>
      ) : answer.error ? (
        <Panel>
          <ErrorState error={answer.error} onRetry={answer.reload} />
        </Panel>
      ) : !answer.data ? (
        <Panel>
          <Spinner label={t('analytics.running')} />
        </Panel>
      ) : (
        <Panel>
          <ResultTable result={answer.data.result} />
        </Panel>
      )}
    </>
  )
}

/** The query with the word at `pos` marked: where the parser stopped. */
function Marked({ text, pos }: { text: string; pos: number }) {
  const at = Math.min(Math.max(pos, 0), text.length)
  const rest = text.slice(at)
  const word = rest.match(/^\S+/)?.[0] ?? ''
  return (
    <>
      {text.slice(0, at)}
      <mark>{word || ' '}</mark>
      {rest.slice(word.length)}
    </>
  )
}

function ResultTable({ result }: { result: AnalyticsResult }) {
  const t = useT()
  if (result.rows.length === 0) return <EmptyState title={t('analytics.none')} hint={t('analytics.none.hint')} />
  return (
    <>
      <div className="table-scroll">
        <table className="data-table">
          <thead>
            <tr>
              {result.columns.map((column) => (
                <th key={column.name} scope="col" className={column.kind === 'number' ? 'align-right' : undefined}>
                  {column.name}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {result.rows.map((row, i) => (
              <tr key={i}>
                {row.map((value, j) => (
                  <td key={j} className={result.columns[j]?.kind === 'number' ? 'align-right num' : undefined}>
                    {cell(result.columns[j]?.name ?? '', value)}
                  </td>
                ))}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      <p className="cell-sub an-count">
        {result.truncated ? t('analytics.truncated', { count: result.rows.length }) : t('analytics.rows', { count: result.rows.length })}
      </p>
    </>
  )
}

/** A trace id is a link to the trace; a number is printed without noise. */
function cell(column: string, value: string | number) {
  if (column === 'trace_id' && typeof value === 'string' && value) {
    return (
      <Link className="cell-link" to={`/traces/${value}`}>
        {value.slice(0, 16)}
      </Link>
    )
  }
  if (typeof value === 'number') {
    return Number.isInteger(value) ? formatCount(value) : value.toFixed(value < 10 ? 2 : 1)
  }
  return value
}
