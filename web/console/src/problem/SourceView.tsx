import { useEffect, useRef } from 'react'

import { useT } from '../i18n/I18nProvider'
import { getErrorSource } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { Spinner } from '../ui/primitives'

/*
 * The code around the failure, with the failing line marked.
 *
 * A file name and a number make somebody go and open the file; this shows them
 * what they would have found, fifty lines each side. It starts scrolled to the
 * line. When the service's code is not connected it says how to connect it, and
 * the stack beside it is still there.
 */
export function SourceView({ service, version, file, line }: { service: string; version?: string; file: string; line: number }) {
  const t = useT()
  const loaded = useResource((signal) => getErrorSource({ service, version, file, line }, signal), [service, version, file, line], 0)
  const marked = useRef<HTMLTableRowElement>(null)
  const excerpt = loaded.data

  useEffect(() => {
    const row = marked.current
    const box = row?.closest<HTMLElement>('.source-scroll')
    if (row && box) box.scrollTop = row.offsetTop - box.clientHeight / 2 + row.clientHeight / 2
  }, [excerpt])

  if (loaded.loading && !excerpt) return <Spinner />
  if (!excerpt?.available || !excerpt.lines) {
    return (
      <div className="source-none">
        <p>{t(`source.reason.${excerpt?.reason ?? 'unreadable'}`, { service, file })}</p>
        {(excerpt?.reason ?? 'not_configured') === 'not_configured' && (
          <pre className="source-howto">{`HELIOS_SOURCE_MAP={"${service}":{"dir":"/src/${service}"}}`}</pre>
        )}
      </div>
    )
  }

  const start = excerpt.start ?? 1
  return (
    <figure className="source">
      <figcaption className="source-head">
        <code>{excerpt.path}</code>
        <span className="source-at">{t('source.line', { line: excerpt.line ?? line })}</span>
        {/* A line number is true of the release that threw it. */}
        <span className="source-at">
          {excerpt.release ? t('source.ref.release', { ref: excerpt.ref ?? '' }) : t('source.ref.unverified')}
        </span>
      </figcaption>
      <div className="source-scroll" tabIndex={0}>
        <table className="source-lines">
          <tbody>
            {excerpt.lines.map((text, index) => {
              const number = start + index
              const here = number === excerpt.line
              return (
                <tr key={number} ref={here ? marked : undefined} className={here ? 'source-here' : undefined}>
                  <td className="source-number num">{number}</td>
                  <td className="source-text">
                    <code>{text || ' '}</code>
                  </td>
                  <td className="source-flag">{here && <span>{t('source.here')}</span>}</td>
                </tr>
              )
            })}
          </tbody>
        </table>
      </div>
    </figure>
  )
}
