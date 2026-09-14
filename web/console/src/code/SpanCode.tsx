import { useMemo } from 'react'

import { ApiError, locateCode } from '../lib/api'
import type { CodeLocateResult, TraceSpan } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { locationLabel, sourceLink } from './code'
import './code.css'
import { useT } from '../i18n/I18nProvider'

/*
 * Where a span came from in source.
 *
 * The mapping has four sources of truth and they are not equally trustworthy —
 * code attributes are exact, a stack frame is nearly so, the endpoint map is
 * right about the function and silent about the line, and a call-graph descent
 * is a guess with a path behind it. The API returns them ranked with the
 * method that produced each, and this renders that ranking rather than picking
 * the top one and presenting it as the answer.
 *
 * A span with nothing to go on renders nothing at all: an empty "Code" heading
 * under every uninstrumented span would be noise on the page an operator reads
 * most.
 */

export interface SpanCodeProps {
  span: TraceSpan
}

export function SpanCode({ span }: SpanCodeProps) {
  const t = useT()
  const request = useMemo(() => {
    const attributes = span.attributes ?? {}
    const file = attributes['code.filepath'] ?? attributes['code.file.path'] ?? ''
    const line = Number(attributes['code.lineno'] ?? attributes['code.line.number'] ?? 0)
    const fn = attributes['code.function'] ?? attributes['code.function.name'] ?? ''
    const stack = attributes['exception.stacktrace'] ?? ''
    return {
      service: span.service,
      ...(file ? { code_file: file } : {}),
      ...(Number.isFinite(line) && line > 0 ? { code_line: line } : {}),
      ...(fn ? { code_function: fn } : {}),
      ...(stack ? { stack } : {}),
      ...(span.http_method ? { http_method: span.http_method } : {}),
      ...(span.http_route ? { http_route: span.http_route } : {}),
      operation: span.operation,
    }
  }, [span])

  // Nothing to ask with: no code attributes, no stack and no route means the
  // endpoint would have to guess from the operation name alone.
  const askable = Boolean(request.code_file || request.stack || request.http_route)

  // Not asking is part of the answer: a span with no location evidence would
  // make the endpoint guess from an operation name, and the request itself is
  // wasted on the page a user scrolls through fastest.
  const resource = useResource<CodeLocateResult | null>(
    (signal) => (askable ? locateCode(request, signal) : Promise.resolve(null)),
    [askable, JSON.stringify(request)],
  )

  if (!askable) return null
  // A 404 here is "no repository is connected for this service", which is the
  // common case and not worth a red box on a trace.
  if (resource.error instanceof ApiError && resource.error.status === 404) return null
  if (resource.loading || !resource.data) return null

  const locations = resource.data.locations ?? []
  if (locations.length === 0) return null

  return (
    <div className="span-code">
      <h4 className="span-code__title">{t('spanCode.title')}</h4>
      <ul className="span-code__list">
        {locations.slice(0, 4).map((location) => {
          const link = sourceLink(resource.data?.repository, location)
          const label = locationLabel(location)
          return (
            <li key={`${location.file}:${location.line}:${location.method}`}>
              <span className="span-code__location">
                {link ? (
                  <a href={link} target="_blank" rel="noreferrer">
                    {label}
                  </a>
                ) : (
                  label
                )}
              </span>
              <span className="span-code__method" title={location.explanation}>
                {location.method} · {Math.round(location.confidence * 100)}% confidence
              </span>
            </li>
          )
        })}
      </ul>

      {(resource.data?.findings ?? []).length > 0 && (
        <ul className="span-code__findings">
          {(resource.data?.findings ?? []).map((finding) => (
            <li key={finding.id}>
              <span className={`code-finding__severity code-finding__severity--${finding.severity}`}>
                {finding.severity}
              </span>{' '}
              {finding.rule_id} · {finding.rule}
            </li>
          ))}
        </ul>
      )}

      {(resource.data?.code_path ?? []).length > 0 && (
        <ol className="span-code__path">
          {(resource.data?.code_path ?? []).map((step) => (
            <li key={`${step.symbol}:${step.position}`}>
              <span className="span-code__step">{step.symbol}</span>
              <span className="span-code__step-score">{Math.round(step.score)}</span>
            </li>
          ))}
        </ol>
      )}
    </div>
  )
}
