import type { DeployVerdict } from '../lib/api'
import { useT } from '../i18n/I18nProvider'

/*
 * How a deploy went, as HELIOS judged it a fixed time after it shipped.
 *
 * The mark sits in the row's heading so a timeline can be scanned for the red
 * one without opening anything; the reasons — only the operations that got
 * worse, each with both numbers — wait behind "More" with the rest of the
 * detail. A deploy judged by time rather than by version says so, because
 * that comparison is the weaker one and should be read as such.
 */

const KNOWN = ['regressed', 'improved', 'unchanged', 'insufficient']

export function DeployVerdictMark({ verdict }: { verdict: DeployVerdict }) {
  const t = useT()
  const word = KNOWN.includes(verdict.verdict) ? verdict.verdict : 'insufficient'
  return (
    <span
      className={`deploy-verdict deploy-verdict-${word}`}
      title={t(`changes.verdict.method.${verdict.method === 'version' ? 'version' : 'time'}`, {
        base: verdict.base,
        target: verdict.target,
      })}
    >
      <span className="deploy-verdict-dot" aria-hidden="true" />
      {t(`changes.verdict.${word}`)}
    </span>
  )
}

export function DeployVerdictReasons({ verdict }: { verdict: DeployVerdict }) {
  const t = useT()
  const worse = (verdict.operations ?? []).filter((op) => op.verdict === 'regressed')
  if (worse.length === 0) return null
  return (
    <div className="deploy-verdict-reasons">
      <p className="timeline-detail">
        {t(`changes.verdict.method.${verdict.method === 'version' ? 'version' : 'time'}`, {
          base: verdict.base,
          target: verdict.target,
        })}
      </p>
      <ul>
        {worse.map((op) => (
          <li key={op.name}>
            <span className="deploy-verdict-op">{op.name}</span>
            {(op.reasons ?? []).map((reason) => (
              <span key={reason} className="deploy-verdict-reason num">
                {reason}
              </span>
            ))}
          </li>
        ))}
      </ul>
    </div>
  )
}
