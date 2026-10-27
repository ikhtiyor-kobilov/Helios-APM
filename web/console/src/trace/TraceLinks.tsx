import { Link } from 'react-router'

import { useT } from '../i18n/I18nProvider'
import { formatClock } from '../lib/format'
import { Panel } from '../ui/primitives'
import { linkTarget } from './links'
import type { TraceLinks as Links } from './links'

/*
 * The traces on either side of this one, for a flow a queue cut in two.
 *
 * Drawn only when there is something to say: most traces are one request
 * from start to finish, and an empty panel on every one of them would teach
 * the reader to skip it on the one where it matters.
 */
export function TraceLinks({ links, onSelect }: { links: Links; onSelect: (spanId: string) => void }) {
  const t = useT()
  if (links.upstream.length === 0 && links.downstream.length === 0 && !links.unavailable) return null

  return (
    <Panel title={t('trace.links.title')} subtitle={t('trace.links.hint')}>
      <div className="trace-links">
        {links.upstream.length > 0 && (
          <section className="trace-links-side" aria-label={t('trace.links.upstream')}>
            <h3 className="trace-section-title">{t('trace.links.upstream')}</h3>
            <ul>
              {links.upstream.map((up) => (
                <li key={`${up.traceId}/${up.spanId}`}>
                  <Link className="cell-link mono" to={linkTarget(up.traceId, up.spanId)}>
                    {up.traceId.slice(0, 16)}…
                  </Link>
                  <button type="button" className="trace-links-from" onClick={() => onSelect(up.from.span_id)}>
                    {t('trace.links.via', { service: up.from.service, operation: up.from.operation })}
                  </button>
                </li>
              ))}
            </ul>
          </section>
        )}

        {(links.downstream.length > 0 || links.unavailable) && (
          <section className="trace-links-side" aria-label={t('trace.links.downstream')}>
            <h3 className="trace-section-title">{t('trace.links.downstream')}</h3>
            {links.unavailable && (
              <p className="section-hint" role="note">
                {t('trace.links.unavailable')}
              </p>
            )}
            {links.downstream.length > 0 && (
              <ul>
                {links.downstream.map((down) => (
                  <li key={`${down.trace_id}/${down.span_id}`}>
                    <Link className="cell-link" to={linkTarget(down.trace_id, down.span_id)}>
                      {down.service} › {down.operation}
                    </Link>
                    <span className="cell-sub">{formatClock(down.start)}</span>
                    <button type="button" className="trace-links-from" onClick={() => onSelect(down.target_span_id)}>
                      {t('trace.links.target')}
                    </button>
                  </li>
                ))}
              </ul>
            )}
            {!links.unavailable && <p className="cell-sub">{t('trace.links.window')}</p>}
          </section>
        )}
      </div>
    </Panel>
  )
}
